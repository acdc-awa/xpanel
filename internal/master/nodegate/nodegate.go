// Package nodegate 实现主控侧的节点 WebSocket 网关：
// 接收节点连接/认证/心跳，维护在线注册表，并向指定节点下发指令。
package nodegate

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/master/xray"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// 心跳与超时参数
const (
	HeartbeatTimeout = 90 * time.Second // 超过此时长无心跳视为失联
	WriteTimeout     = 10 * time.Second
	AskTimeout       = 30 * time.Second // 指令等待回执超时（需 > testTimeout + stopGracePeriod + RTT）
	// UpgradeAskTimeout 自升级指令等待回执超时：节点需从 GitHub Releases 拉取二进制
	//（网络慢时可达数分钟），且成功回执在二进制替换完成后才发出。
	UpgradeAskTimeout = 5 * time.Minute
	PongWait          = 60 * time.Second // 等待 pong 回复超时
	PingPeriod        = (PongWait * 9) / 10

	// enforcedThrottle 事件驱动超额/到期处置的节流窗口：同一用户命中后 30 秒内不重复
	// 触发全节点同步（仅在全在线节点同步成功后才记录；用户被移除后不再产生上报，正常只触发一次）。
	enforcedThrottle = 30 * time.Second

	// nodeReportSampleInterval node_reports 落库采样间隔。心跳仍按 heartbeat_interval（默认 30s）
	// 保活并即时更新 servers.last_seen_at/status，但监控指标行按此间隔抽稀落库——30s 一行会让
	// 每个节点每天产生 2880 行（含索引约 0.4MB/天/节点），是 node_reports 膨胀的主因。
	// 取 1 分钟：节点监控曲线最长回看 7 天、读取时再按 1m/3m/10m/1h 二次分桶，
	// 1 分钟采样对全部区间都不降分辨率。
	nodeReportSampleInterval = time.Minute
)

// NodeMetricsSnapshot 节点实时指标纯内存快照（供实时大盘毫秒级无锁读取，0 磁盘 I/O）。
type NodeMetricsSnapshot struct {
	ServerID    uint64  `json:"server_id"`
	CPU         float64 `json:"cpu"`
	Mem         float64 `json:"mem"`
	MemTotal    uint64  `json:"mem_total"`
	Disk        float64 `json:"disk"`
	DiskTotal   uint64  `json:"disk_total"`
	OnlineUsers int     `json:"online_users"`
	// OnlineIPs 每用户在线连接源 IP 快照（心跳 payload 原样引用：每帧新解析、只读共享、
	// 替换式更新，不就地修改）。在线用户面板优先读本字段（与 dashboard 人数同源同帧），
	// servers.online_ips 列只作主控重启后的兜底与历史留痕。
	OnlineIPs   []protocol.OnlineUserIPs `json:"online_ips,omitempty"`
	RxRate      float64                  `json:"rx_rate"`
	TxRate      float64                  `json:"tx_rate"`
	RxBytes     uint64                   `json:"rx_bytes"`
	TxBytes     uint64                   `json:"tx_bytes"`
	XrayRunning bool                     `json:"xray_running"`
	// Conns 连接数快照（心跳 payload 原样引用；nil = 该节点不上报，不展示）。
	Conns *protocol.ConnStatsPayload `json:"conns,omitempty"`
	// UserRates 每（用户, 入站）瞬时速率（2026-11-01，仅快车道携带；nil = 旧 agent 不上报）。
	// 只在内存里，不落库：与 CPU/内存实时值同口径，历史曲线不进 node_reports。
	UserRates []protocol.UserRatePayload `json:"user_rates,omitempty"`
	// BootID 与 NICs（2026-12-23）：内核启动标识与本机探测网卡清单（心跳上报，供面板选网卡）。
	BootID string             `json:"boot_id,omitempty"`
	NICs   []protocol.NICInfo `json:"nics,omitempty"`
	// MetricsAt 最近一帧快车道指标的到达时刻（零值 = 从未收到过快车道数据）。
	MetricsAt time.Time `json:"metrics_at"`
	// OnlineAt 最近一帧 online 活跃用户遥测（含速率）的到达时刻（telemetry_v2）。
	OnlineAt   time.Time `json:"online_at"`
	ReportedAt time.Time `json:"reported_at"`
}

// Conn 一条节点连接。
type Conn struct {
	ServerID uint64
	NodeID   string
	WS       *websocket.Conn
	Send     chan []byte
	done     chan struct{} // 关闭信号：通知 writePump 退出（代替关闭 Send，避免与并发 Send/Ask 竞态）
	LastSeen atomic.Int64  // unix 秒：readPump/pong 写，IsOnline/watchdog 读，必须原子
	// settingsSynced 运行时设置（上报/心跳周期）是否已成功下发至当前连接：建连为 false，
	// PushAgentSettings 成功置 true；watchdog 2 分钟补推循环据此决定是否重试（失败不置位）。
	settingsSynced atomic.Bool
	// usersSynced 用户名单与账期映射是否已成功下发至当前连接：建连为 false，
	// SyncUsers 成功置 true；watchdog 2 分钟补推循环据此决定是否重试（失败不置位）。
	// 用户变更 / 账期切换广播（SyncUsersToAll）时重置为 false，确保在线节点必定补推成功。
	usersSynced atomic.Bool
	// lastReportAt 上次 node_reports 落库时刻（采样节流）。仅 readPump 所在 goroutine
	// 读写，无需加锁；重连新建 Conn 时为零值，首帧心跳立即落库。
	lastReportAt time.Time
	// lastDBUpdate 上次向 SQLite servers 表同步 last_seen_at 的时刻（节流保护，避免高频帧压满单连接池）。
	lastDBUpdate time.Time
	// lastOnlineDBUpdate 上次向 SQLite servers.online_ips 同步的时刻（telemetry_v2 独立 30s 节流）。
	lastOnlineDBUpdate time.Time
	// lastOnlineEmpty 上次写入 servers.online_ips 是否已为空数组 "[]"（避免停机期间每 30s 重复空写）。
	lastOnlineEmpty bool
	// lastXrayState 上次上报的 xray 运行状态（内存缓存，用于避免高频心跳每帧查库判断跃迁）。
	lastXrayState string
	// lastXrayError 上次上报的 xray 告警文本（内存缓存，用于告警出现或清空时立即落库，不干等 30s 节流）。
	lastXrayError string
	// lastDiskHash 上次上报的磁盘配置哈希（内存缓存，用于避免高频心跳每帧查库判断偏离）。
	lastDiskHash string
	// bootID 本连接的 Linux 内核启动标识（telemetry_v2 由 auth 首帧交接，供 metrics 网卡差分防误判）。
	bootID string
	// lastDriftRepairAt 上次因磁盘偏离发起冷推修复的时刻（unix 秒，节流用）：偏离期间
	// 每帧心跳都会命中，而冷推包含 Stop+Start，必须限频；失败由待推送补推循环（2 分钟）兜底。
	lastDriftRepairAt atomic.Int64
	// metricsLane 该连接是否走快车道（收到过首帧 metrics 即置位）：置位后心跳只写慢字段，
	// 实时字段（CPU/网速）一律以快车道为准，避免心跳里缺失的零值把快车道读数覆盖掉。
	metricsLane atomic.Bool
	// telemetryV2 该连接是否处于遥测协议 v2（auth 扩展字段 / online / node_event 置位）：
	// 置位后 metrics 接管 mem/disk 与 last_seen_at 30s 落库，online 独占在线名单与每用户速率，
	// node_event + auth 独占 xray 状态与配置哈希。
	telemetryV2 atomic.Bool
	// telemetryV2Disabled 当主控 auth_ok.caps 显式不含 CapTelemetryV2（回滚开关）时置位，
	// 防止后续意外到达的 online/node_event 帧绕过回滚开关强行切入 v2 语义。
	telemetryV2Disabled atomic.Bool
	// xrayRunning 当前节点 xray 运行态（auth / node_event / heartbeat 维护），
	// 用于拦截 xray 刚停机瞬间迟到的 online 帧把已清零的在线名单写回。
	xrayRunning atomic.Bool

	// 1 分钟落库采样窗口内的聚合指标跟踪（避免单点采样漏采瞬时尖峰）：
	windowRxRateMax float64
	windowTxRateMax float64
	windowCPUSum    float64
	windowCPUCount  int
	windowMemLast   float64
	windowMemTotal  uint64
	windowDiskLast  float64
	windowDiskTotal uint64
	windowUsersMax  int
	windowRxBytes   uint64
	windowTxBytes   uint64
	// 连接数窗口（快/慢车道都携带，取窗口末值）：windowConnSeen 区分「这一分钟确实上报了
	// 连接数」与「旧 agent / 非 Linux 节点整窗没数据」——后者落库必须是 NULL，不能写成 0。
	windowConnEstablished int
	windowConnTotal       int
	windowConnUDP         int
	windowConnSeen        bool

	mu     sync.Mutex
	closed bool
}

// touch 更新最近活跃时间。
func (c *Conn) touch() { c.LastSeen.Store(time.Now().Unix()) }

// diskRepairInterval 磁盘偏离冷推修复的最小间隔：与看门狗对待推送配置的补推周期一致。
// 修复失败时 pending 行保持待推送，2 分钟补推循环会自动重试，不必靠心跳每帧重开一轮。
const diskRepairInterval = 2 * time.Minute

// beginDriftRepair 申请一次冷推修复名额（同一连接每 diskRepairInterval 最多一次）。
func (c *Conn) beginDriftRepair(now time.Time) bool {
	last := c.lastDriftRepairAt.Load()
	if last != 0 && now.Sub(time.Unix(last, 0)) < diskRepairInterval {
		return false
	}
	return c.lastDriftRepairAt.CompareAndSwap(last, now.Unix())
}

// closeSafe 幂等关闭：置 closed、关闭 done 通知 writePump 退出、关闭 WS。
// 注意：这里刻意不 close(c.Send)——Send 通道可能正被并发 Send/Ask 选中发送，
// 关闭它会触发 "send on closed channel" panic（详见 reliability_test.go 的竞态说明）。
func (c *Conn) closeSafe() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.done)
		if c.WS != nil {
			_ = c.WS.Close()
		}
	}
}

type pendingReq struct {
	serverID uint64
	ch       chan *protocol.ResultPayload
}

// Hub 节点连接注册表。
type Hub struct {
	DB       *gorm.DB
	Traffic  contracts.TrafficService
	Config   contracts.ConfigService
	Upgrader websocket.Upgrader
	// CertPusher 节点上线后补推待推证书的回调（U7，由 main 注入 api 层实现）。
	CertPusher func(serverID uint64)
	// CertSyncer 在 PushPending 发送 MsgPushConfig 前同步调用，确保目标配置引用的全部托管服务端证书
	// 已推送并被节点确认落盘；返回错误时 PushPending 会暂缓下发配置，避免 xray 因缺证书无法启动。
	CertSyncer func(serverID uint64, configJSON string) error
	// CertGC 在 PushPending 成功应用新配置（MarkPushedIfSame）后异步调用，清理节点上不再被引用的托管证书目录。
	CertGC func(serverID uint64)
	// CAPusher 节点上线后按需推送 CA 根证书的回调（由 main 注入 api 层实现）。
	// 在 PushPending 之前**同步**调用：配置里的 certificateFile 生效前文件必须已落盘。
	CAPusher func(serverID uint64)

	mu      sync.RWMutex
	conns   map[uint64]*Conn       // by server_id
	pending map[string]*pendingReq // 请求 id → 回执请求
	wg      sync.WaitGroup
	quit    chan struct{}

	metricsMu     sync.RWMutex
	latestMetrics map[uint64]*NodeMetricsSnapshot // server_id → 最新内存指标快照（0 磁盘 I/O）

	upgradeMu     sync.RWMutex
	upgradeStatus map[uint64]*protocol.UpgradeProgressPayload // server_id → 最新升级进度

	enforcedMu  sync.Mutex
	enforcedAt  map[uint64]time.Time // 事件驱动处置节流：userID → 上次同步成功时刻（watchdog 定期清理）
	enforcedSeq uint64               // ClearEnforcedThrottle 递增序列，防在途同步完成后写回陈旧节流记录

	// 服务器网卡分桶聚合（2026-12-23 schema v11）：按单张网卡 + boot_id 差分落小时/重置分钟桶，60s 落库一次。
	// nicMu 只保护 map/计数器的读写（帧路径与 watchdog 并发），DB 写入在锁外完成。
	nicMu        sync.Mutex
	nicAcc       map[uint64]*nicAccumulator
	nicConfigs   map[uint64]*models.Server // 缓存各服务器重置规则（用于 O(1) 计算桶起点）
	nicLoc       *time.Location            // 缓存业务时区（每轮 flush/加载刷新，快车道 0 DB 读）
	lastNICFlush time.Time
	nicFlushMu   sync.Mutex // 串行化 flush（watchdog 与 Shutdown 可能先后触发）

	pushLocks sync.Map // map[uint64]*sync.Mutex：按 serverID 串行化 PushPending，防上线/定时器/编辑并发重入
	syncLocks sync.Map // map[uint64]*sync.Mutex：按 serverID 串行化 SyncUsers，防并发热更旧快照覆盖新快照

	// advertisedCaps 仅用于单测覆写 auth_ok.caps（nil 时使用 masterAdvertisedCaps），避免并发改包级变量。
	advertisedCaps []string
}

type nicDeltaPair struct {
	rx int64
	tx int64
}

// nicAccumulator 单个服务器的网卡累计计数器状态。
type nicAccumulator struct {
	baseline services.NICBaseline
	pending  map[int64]*nicDeltaPair // bucketStart (UTC unix 秒) → 尚未落库的增量
}

// nicFlushInterval 网卡日聚合落库周期。与 node_reports 的 1 分钟采样同节奏：
// 面板列表读到的最多是 1 分钟前的数据，代价是每个服务器每天最多 1440 次极小 upsert。
const nicFlushInterval = time.Minute

// NewHub 构造网关。
func NewHub(db *gorm.DB, traffic contracts.TrafficService, config contracts.ConfigService) *Hub {
	h := &Hub{
		DB:      db,
		Traffic: traffic,
		Config:  config,
		Upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			// P2-4：无 Origin 的 agent/CLI 放行；浏览器带 Origin 时仅允许与请求 Host 同源。
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")
				if origin == "" {
					return true
				}
				u, err := url.Parse(origin)
				if err != nil || u.Host == "" {
					return false
				}
				return strings.EqualFold(u.Host, r.Host)
			},
		},
		conns:   make(map[uint64]*Conn),
		pending: make(map[string]*pendingReq),
		quit:    make(chan struct{}),
	}
	h.latestMetrics = make(map[uint64]*NodeMetricsSnapshot)
	h.enforcedAt = make(map[uint64]time.Time)
	h.upgradeStatus = make(map[uint64]*protocol.UpgradeProgressPayload)
	h.nicAcc = make(map[uint64]*nicAccumulator)
	h.nicConfigs = make(map[uint64]*models.Server)
	h.lastNICFlush = time.Now()
	h.loadNICBaselines()
	h.wg.Add(1)
	go h.watchdog()
	return h
}

// Shutdown 优雅关闭：停止 watchdog，断开所有节点连接。
func (h *Hub) Shutdown() {
	close(h.quit)
	h.wg.Wait()
	// watchdog 已停：把最后一个 flush 窗口的网卡增量落库（best effort，失败仅日志）。
	h.flushNIC(time.Now())
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.conns {
		c.closeSafe()
	}
}

// ServeWS 处理节点 WebSocket 连接。
func (h *Hub) ServeWS(c *gin.Context) {
	ws, err := h.Upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(1024 * 1024)

	// 第一步必须是 auth
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, data, err := ws.ReadMessage()
	if err != nil {
		_ = ws.Close()
		return
	}
	msg, err := protocol.Decode(data)
	if err != nil || msg.Type != protocol.MsgAuth {
		_ = h.writeRaw(ws, protocol.MsgAuthBad, "", protocol.ResultPayload{OK: false, Error: "首条消息必须是 auth"})
		_ = ws.Close()
		return
	}
	var auth protocol.AuthPayload
	if err := msg.PayloadTo(&auth); err != nil {
		_ = ws.Close()
		return
	}

	server, err := h.authenticate(auth)
	if err != nil {
		_ = h.writeRaw(ws, protocol.MsgAuthBad, msg.ID, protocol.ResultPayload{OK: false, Error: err.Error()})
		_ = ws.Close()
		return
	}

	now := time.Now()
	conn := &Conn{
		ServerID:      server.ID,
		NodeID:        server.NodeID,
		WS:            ws,
		Send:          make(chan []byte, 64),
		done:          make(chan struct{}),
		lastXrayState: server.XrayState,
		lastXrayError: server.XrayLastError,
		lastDiskHash:  server.XrayDiskHash,
	}
	conn.xrayRunning.Store(server.XrayRunning)
	conn.LastSeen.Store(now.Unix())
	h.register(conn)
	// 认证回执携带能力声明：
	//   - CapTrafficAck：流量批次等落库回执才删；
	//   - CapMetricsSplit：旧快车道兼容；
	//   - CapTelemetryV2：遥测协议 v2（拆分 metrics/online/node_event，停发周期 heartbeat）。
	advCaps := h.advertisedCaps
	if advCaps == nil {
		advCaps = masterAdvertisedCaps
	}
	_ = h.writeRaw(ws, protocol.MsgAuthOK, msg.ID, protocol.AuthOKPayload{
		OK:   true,
		Caps: append([]string(nil), advCaps...),
	})
	_ = ws.SetReadDeadline(time.Time{})

	// 同步写入在线状态与 auth 首帧携带的元数据/初始状态（caps / boot_id / nics / xray_* / disk_hash）：
	// 必须在启动 CertPusher / CAPusher / PushPending 之前落库并写内存，消灭上线瞬间能力与哈希竞态窗口。
	// needRepair 不在 applyAuthMetadata 内并发启动，而是交由下方上线 goroutine 在 CertPusher/PushPending 后串行执行。
	allowV2 := hasCap(advCaps, protocol.CapTelemetryV2)
	if !allowV2 {
		conn.telemetryV2Disabled.Store(true)
	}
	needRepair := h.applyAuthMetadata(conn, auth, now, allowV2)

	// 先启动写泵，保证随后的上线推送 goroutine（CertPusher/PushPending/repairDisk/SyncUsers/PushAgentSettings）
	// 发起的指令能立即发出，不阻塞 WS 收发循环。
	go h.writePump(conn)

	// 节点上线：先补推证书，再补推待推送配置（避免配置引用本地证书但文件尚未落盘导致 -test 失败）；
	// 若 auth 首帧检出磁盘哈希偏离，则在证书与待推送就位后串行执行 repairDisk 冷推修复。
	// 旧证书目录 GC 严格放到最后：有待推送或有磁盘偏离时均由冷推成功后的 PushPending -> CertGC 负责，
	// 仅在既无待推送又无磁盘偏离时在此直接触发一次 CertGC，杜绝修复/换证生效前误删现役或回滚证书。
	go func(id uint64, repair bool) {
		if h.CertPusher != nil {
			h.CertPusher(id)
		}
		hadPending := false
		if h.Config != nil {
			if p, err := h.Config.GetPending(id); err == nil && p != nil && p.Status != "pushed" {
				hadPending = true
			}
		}
		h.PushPending(id)
		if repair {
			h.repairDisk(id)
		} else if !hadPending && h.CertGC != nil {
			h.CertGC(id)
		}
	}(server.ID, needRepair)
	// 重连即对齐最新有效用户名单：离线期间发生的用户超额/到期/禁用，PushPending 推的
	// 可能是旧配置，热更一次立即移除，不必等 1h 校准（2026-09-01）
	go func(id uint64) {
		if err := h.SyncUsers(id); err != nil {
			log.Printf("nodegate: 节点 %d 上线同步用户列表失败: %v", id, err)
		}
	}(server.ID)
	// 下发当前运行时设置（上报/心跳周期，设置页可调；旧 agent 静默忽略，yaml 兜底）
	go h.PushAgentSettings(server.ID)

	h.readPump(conn)
}

// authenticate 校验 node_id + secret。
// 节点不存在与密钥错误统一文案：WS 认证端点无需账号即可访问，分开提示等于给出
// 「node_id 是否存在」的探测 oracle（2026-10-28 审查 P3-1）。
func (h *Hub) authenticate(a protocol.AuthPayload) (*models.Server, error) {
	errAuthFailed := errors.New("服务器认证失败")
	var server models.Server
	if err := h.DB.Where("node_id = ?", a.NodeID).First(&server).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errAuthFailed
		}
		return nil, errors.New("数据库错误")
	}
	// 无认证端点上的密钥比较必须恒定时间，防按字节猜解的时序侧信道。
	if subtle.ConstantTimeCompare([]byte(util.HashSecret(a.Secret)), []byte(server.Secret)) != 1 {
		return nil, errAuthFailed
	}
	return &server, nil
}

func (h *Hub) register(conn *Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// 同节点旧连接替换
	if old, ok := h.conns[conn.ServerID]; ok {
		old.closeSafe()
	}
	h.conns[conn.ServerID] = conn
}

func (h *Hub) unregister(conn *Conn) {
	h.mu.Lock()
	if cur, ok := h.conns[conn.ServerID]; ok && cur == conn {
		delete(h.conns, conn.ServerID)
	}
	_, hasReplacement := h.conns[conn.ServerID]

	// 当节点连接断开时，若该节点有等待回执的 Ask 指令，立即以错误唤醒，
	// 避免调用方（如自升级等待 5 分钟、配置推送等待 30 秒）在连接断开后死等满超时
	if !hasReplacement {
		for id, req := range h.pending {
			if req.serverID == conn.ServerID {
				select {
				case req.ch <- &protocol.ResultPayload{OK: false, Error: "服务器连接已断开"}:
				default:
				}
				delete(h.pending, id)
			}
		}
	}
	h.mu.Unlock()
	conn.closeSafe() // 幂等；只关闭 done/WS，不关闭 Send 通道（避免与并发 Send 竞态 panic）

	// P2-10：仅当注册表中已无该节点的新连接时才把 DB 状态置 0，
	// 避免旧连接退出与新连接注册交错时把在线节点短暂标离线。
	if !hasReplacement {
		if h.DB != nil {
			h.DB.Model(&models.Server{}).Where("id = ?", conn.ServerID).
				Update("status", 0)
		}
		// 节点彻底离线时，内存快照中的瞬时速率、在线人数与在线 IP 列表归零
		h.metricsMu.Lock()
		if h.latestMetrics != nil {
			if m, ok := h.latestMetrics[conn.ServerID]; ok && m != nil {
				m.RxRate = 0
				m.TxRate = 0
				m.OnlineUsers = 0
				m.OnlineIPs = nil
				m.XrayRunning = false
				m.UserRates = nil
			}
		}
		h.metricsMu.Unlock()
	}
}

// GetLatestMetrics 获取单个节点的最新纯内存监控快照。
func (h *Hub) GetLatestMetrics(serverID uint64) (*NodeMetricsSnapshot, bool) {
	h.metricsMu.RLock()
	defer h.metricsMu.RUnlock()
	if h.latestMetrics == nil {
		return nil, false
	}
	m, ok := h.latestMetrics[serverID]
	if !ok || m == nil {
		return nil, false
	}
	cp := *m
	if !h.IsOnline(serverID) {
		cp.RxRate = 0
		cp.TxRate = 0
		cp.OnlineUsers = 0
		cp.OnlineIPs = nil
		cp.XrayRunning = false
		cp.UserRates = nil // 离线不给死节点展示冻结的速率
	}
	return &cp, true
}

// GetAllLatestMetrics 获取所有节点的最新纯内存监控快照映射（副本）。
func (h *Hub) GetAllLatestMetrics() map[uint64]*NodeMetricsSnapshot {
	h.metricsMu.RLock()
	defer h.metricsMu.RUnlock()
	res := make(map[uint64]*NodeMetricsSnapshot, len(h.latestMetrics))
	for id, m := range h.latestMetrics {
		if m != nil {
			cp := *m
			if !h.IsOnline(id) {
				cp.RxRate = 0
				cp.TxRate = 0
				cp.OnlineUsers = 0
				cp.OnlineIPs = nil
				cp.XrayRunning = false
				cp.UserRates = nil
			}
			res[id] = &cp
		}
	}
	return res
}

// SetMetricsForTest 供测试注入模拟指标快照。
func (h *Hub) SetMetricsForTest(serverID uint64, m *NodeMetricsSnapshot) {
	h.metricsMu.Lock()
	if h.latestMetrics == nil {
		h.latestMetrics = make(map[uint64]*NodeMetricsSnapshot)
	}
	h.latestMetrics[serverID] = m
	h.metricsMu.Unlock()
}

// SetOnlineForTest 供测试注册模拟在线连接。
func (h *Hub) SetOnlineForTest(serverID uint64, lastSeen time.Time) {
	h.mu.Lock()
	conn := &Conn{ServerID: serverID, done: make(chan struct{})}
	conn.LastSeen.Store(lastSeen.Unix())
	h.conns[serverID] = conn
	h.mu.Unlock()
}

// readPump 读取消息循环。
func (h *Hub) readPump(conn *Conn) {
	defer func() {
		h.unregister(conn)
		conn.closeSafe()
	}()
	_ = conn.WS.SetReadDeadline(time.Now().Add(PongWait))
	conn.WS.SetPongHandler(func(string) error {
		_ = conn.WS.SetReadDeadline(time.Now().Add(PongWait))
		conn.touch()
		return nil
	})
	for {
		_, data, err := conn.WS.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.WS.SetReadDeadline(time.Now().Add(PongWait)) // 每次收到有效数据帧均续期
		msg, err := protocol.Decode(data)
		if err != nil {
			continue
		}
		conn.touch()
		switch msg.Type {
		case protocol.MsgHeartbeat:
			h.handleHeartbeat(conn, msg)
		case protocol.MsgMetrics:
			h.handleMetrics(conn, msg)
		case protocol.MsgOnline:
			h.handleOnline(conn, msg)
		case protocol.MsgNodeEvent:
			h.handleNodeEvent(conn, msg)
		case protocol.MsgResult:
			h.handleResult(msg)
		case protocol.MsgTrafficReport:
			h.handleTrafficReport(conn, msg)
		case protocol.MsgUpgradeProgress:
			h.handleUpgradeProgress(conn, msg)
		}
	}
}

// SetUpgradeStatus 记录或更新指定节点的升级进度。
func (h *Hub) SetUpgradeStatus(serverID uint64, p *protocol.UpgradeProgressPayload) {
	h.upgradeMu.Lock()
	defer h.upgradeMu.Unlock()
	h.upgradeStatus[serverID] = p
}

// GetUpgradeStatus 获取指定节点的最新升级进度（空表示未在升级）。
func (h *Hub) GetUpgradeStatus(serverID uint64) *protocol.UpgradeProgressPayload {
	h.upgradeMu.RLock()
	defer h.upgradeMu.RUnlock()
	if st, ok := h.upgradeStatus[serverID]; ok {
		cp := *st
		return &cp
	}
	return nil
}

// GetUpgradeStatuses 批量获取升级进度快照（ids 为空 = 全部有记录的节点），供批量升级总览轮询。
func (h *Hub) GetUpgradeStatuses(ids []uint64) map[uint64]*protocol.UpgradeProgressPayload {
	h.upgradeMu.RLock()
	defer h.upgradeMu.RUnlock()
	want := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	out := make(map[uint64]*protocol.UpgradeProgressPayload, len(h.upgradeStatus))
	for id, st := range h.upgradeStatus {
		if len(want) > 0 && !want[id] {
			continue
		}
		cp := *st
		out[id] = &cp
	}
	return out
}

// handleUpgradeProgress 接收节点升级进度上报并缓存。
func (h *Hub) handleUpgradeProgress(conn *Conn, msg *protocol.Message) {
	var p protocol.UpgradeProgressPayload
	if err := msg.PayloadTo(&p); err != nil {
		return
	}
	h.SetUpgradeStatus(conn.ServerID, &p)
}

// handleTrafficReport 处理节点流量上报（批次去重 + 落库确认）+ 事件驱动超额/到期处置：
// 落库后对本帧涉及用户做增量限额判定，命中即热更全节点用户列表（gRPC 秒级移除，
// 不重启 xray）——「超额后还能跑流量 ~1h」问题的根治路径（2026-09-01），
// 最坏端到端时延从 1h 校准兜底降为 ≈1 个上报周期。
//
// 投递确认（审计 F1）：Save 把「批次去重记录 + 流量写入」放在同一事务，提交成功才回
// traffic_ack(ok)。节点只有收到 ok 才删本地 outbox 批次——主控写库失败/崩溃/回执丢失时
// 节点保留并重发，重复投递由 BatchID 去重兜住。失败回 ok=false 仅供节点日志定位原因
// （节点按自己的节奏重试，不依赖本回执调度）。旧 agent 不带 BatchID：不回执，维持旧行为。
func (h *Hub) handleTrafficReport(conn *Conn, msg *protocol.Message) {
	if h.Traffic == nil {
		return
	}
	var tr protocol.TrafficReportPayload
	if err := msg.PayloadTo(&tr); err != nil {
		return
	}
	ids, err := h.Traffic.Save(tr, conn.ServerID)
	if err != nil {
		log.Printf("nodegate: 流量落库失败 (server=%d): %v", conn.ServerID, err)
		h.ackTraffic(conn, tr.BatchID, false, "流量落库失败")
		return
	}
	// 落库成功（含「批次重复投递、本次无新增」）→ 确认，节点据此删批
	h.ackTraffic(conn, tr.BatchID, true, "")
	if len(ids) == 0 {
		return
	}
	violators, err := h.Traffic.FindViolators(ids)
	if err != nil {
		log.Printf("nodegate: 超额/到期判定失败 (server=%d): %v", conn.ServerID, err)
		return
	}
	if len(violators) == 0 {
		return
	}
	// 节流：同一用户 30 秒内不重复触发（仅在全部在线节点实际同步成功后才写入，失败不记录）。
	now := time.Now()
	var fireIDs []uint64
	h.enforcedMu.Lock()
	startSeq := h.enforcedSeq
	for _, id := range violators {
		if last, ok := h.enforcedAt[id]; !ok || now.Sub(last) >= enforcedThrottle {
			fireIDs = append(fireIDs, id)
		}
	}
	h.enforcedMu.Unlock()
	if len(fireIDs) == 0 {
		return
	}
	log.Printf("nodegate: 流量上报触发违规处置（超额/到期）共 %d 用户，热更全节点用户列表: %v", len(fireIDs), fireIDs)
	h.syncUsersToAll(func(allOK bool) {
		if !allOK {
			return
		}
		doneAt := time.Now()
		h.enforcedMu.Lock()
		if h.enforcedSeq == startSeq {
			if h.enforcedAt == nil {
				h.enforcedAt = make(map[uint64]time.Time)
			}
			for _, id := range fireIDs {
				h.enforcedAt[id] = doneAt
			}
		}
		h.enforcedMu.Unlock()
	})
}

// ackTraffic 回流量批次落库回执（审计 F1）。batchID 为空（旧 agent 不带批次号）时静默跳过。
// 走 conn.Send 队列而非直写 WS：本函数在 readPump goroutine 上执行，直写会与 writePump 争用
// 连接并可能阻塞读循环。带超时与 done 兜底，连接关闭后不空等。
func (h *Hub) ackTraffic(conn *Conn, batchID string, ok bool, errMsg string) {
	if batchID == "" {
		return
	}
	data, err := protocol.Encode(protocol.MsgTrafficAck, "",
		protocol.TrafficAckPayload{BatchID: batchID, OK: ok, Error: errMsg})
	if err != nil {
		return
	}
	select {
	case conn.Send <- data:
	case <-conn.done:
	case <-time.After(time.Second):
		log.Printf("nodegate: 流量回执入队超时 (server=%d batch=%s ok=%v)", conn.ServerID, batchID, ok)
	}
}

// ClearEnforcedThrottle 清理指定用户的超额/到期处置节流记录（续费、重置流量或恢复订阅/状态时调用）。
func (h *Hub) ClearEnforcedThrottle(userIDs ...uint64) {
	if len(userIDs) == 0 {
		return
	}
	h.enforcedMu.Lock()
	h.enforcedSeq++
	for _, id := range userIDs {
		delete(h.enforcedAt, id)
	}
	h.enforcedMu.Unlock()
}

// pruneEnforced 清理过期的处置节流记录，防 map 无界增长（watchdog 15s tick 调用）。
func (h *Hub) pruneEnforced() {
	cut := time.Now().Add(-10 * time.Minute)
	h.enforcedMu.Lock()
	defer h.enforcedMu.Unlock()
	for id, at := range h.enforcedAt {
		if at.Before(cut) {
			delete(h.enforcedAt, id)
		}
	}
}

func (h *Hub) handleHeartbeat(conn *Conn, msg *protocol.Message) {
	var hb protocol.HeartbeatPayload
	_ = msg.PayloadTo(&hb)
	now := time.Now()
	conn.touch()

	// 在线数按去重用户口径重算：统计键按入站区分后同一用户每入站一个 email 条目，
	// agent 直接计数会重复计人；快照为空（旧 agent）沿用其计数。
	onlineUsers := hb.OnlineUsers
	if len(hb.OnlineIPs) > 0 {
		onlineUsers = xray.CountDistinctOnlineUsers(hb.OnlineIPs)
	}

	// xray 进程不在 = 必然无人在线。旧 agent 在进程死掉后仍会携带冻结的 OnlineIPs
	// 心跳（本批起的新 agent 发送前已自行清零），收帧侧归零兜底，不给死节点展示残影；
	// 对新 agent 是幂等空操作。
	if !hb.XrayRunning {
		onlineUsers = 0
		hb.OnlineIPs = nil
	}

	// 1. 每一帧心跳都无条件立即更新纯内存快照的**慢字段**（0 磁盘 I/O）。
	//    就地更新而不是整结构替换：快车道的 CPU/网速/速率不能被慢帧的零值清空。
	if !h.isCurrentConn(conn) {
		return
	}
	conn.xrayRunning.Store(hb.XrayRunning)
	if hb.BootID != "" {
		conn.bootID = hb.BootID
	}
	metricsLane := conn.metricsLane.Load()
	h.upsertMetrics(conn.ServerID, func(m *NodeMetricsSnapshot) {
		m.Mem = hb.Mem
		m.MemTotal = uint64(hb.MemTotal)
		m.Disk = hb.Disk
		m.DiskTotal = uint64(hb.DiskTotal)
		m.OnlineUsers = onlineUsers
		m.OnlineIPs = hb.OnlineIPs
		m.XrayRunning = hb.XrayRunning
		if hb.BootID != "" {
			m.BootID = hb.BootID
		}
		if len(hb.NICs) > 0 {
			m.NICs = hb.NICs
		}
		// 连接数两车道都携带（服务器列表读 servers 表的三个列，需要在慢车道上也落库）；
		// nil = 旧 agent / 非 Linux 节点没上报，不能覆盖快车道已有的值。
		if hb.Conns != nil {
			m.Conns = hb.Conns
		}
		m.ReportedAt = now
		if !metricsLane {
			// 旧 agent / 未协商快车道：实时字段仍由心跳承载（拆分前行为，逐字节一致）
			m.CPU = hb.CPU
			m.RxRate = hb.RxRate
			m.TxRate = hb.TxRate
			m.RxBytes = hb.RxBytes
			m.TxBytes = hb.TxBytes
		}
	})

	// 2. 窗口聚合：累积 1 分钟内的峰值与总量（避免点采样漏采瞬时尖峰）。
	//    走快车道的连接上 CPU/网速只由快帧贡献，心跳这里只聚合慢字段——
	//    否则心跳里缺失的零值会把均值/峰值拉低。
	if !metricsLane {
		h.recordFastWindow(conn, hb.CPU, hb.RxRate, hb.TxRate, hb.RxBytes, hb.TxBytes)
		bootID := hb.BootID
		if bootID == "" {
			bootID = conn.bootID
		}
		h.accumulateNIC(conn.ServerID, now, bootID, hb.NICCounters, hb.RxBytes, hb.TxBytes)
	}
	h.recordSlowWindow(conn, hb.Mem, uint64(hb.MemTotal), hb.Disk, uint64(hb.DiskTotal), onlineUsers)
	h.recordConnWindow(conn, hb.Conns)

	// 3. 构建 servers 表更新字段（与 auth / node_event 共用 applyNodeState 判定状态跃迁与磁盘偏离）
	updates := map[string]any{
		"status":       1,
		"last_seen_at": now,
		"xray_running": hb.XrayRunning,
	}
	if hb.Version != "" { // 旧 agent 不上报版本，不覆盖已有值
		updates["agent_version"] = hb.Version
	}
	if len(hb.Caps) > 0 { // 旧 agent 不上报能力，不覆盖已有值
		updates["agent_caps"] = strings.Join(hb.Caps, ",")
	}
	if hb.XrayVersion != "" { // 旧 agent 不上报内核版本，不覆盖已有值
		updates["xray_version"] = hb.XrayVersion
	}
	if hb.Conns != nil { // 旧 agent / 非 Linux 节点不上报连接数，不覆盖已有值
		updates["conn_tcp_established"] = hb.Conns.TCPEstablished
		updates["conn_tcp_total"] = hb.Conns.TCPTotal
		updates["conn_udp"] = hb.Conns.UDP
	}
	st := nodeStateInput{
		XrayState:     hb.XrayState,
		XrayLastError: hb.XrayLastError,
		XrayErrorAt:   hb.XrayErrorAt,
		XrayFailures:  hb.XrayFailures,
		DiskHash:      hb.DiskHash,
		RunningHash:   hb.RunningHash,
	}
	prevXrayState, stateChanged, needRepair := h.applyNodeState(conn, st, updates, now)
	if len(hb.OnlineIPs) == 0 {
		updates["online_ips"] = "[]"
	} else if b, err := json.Marshal(hb.OnlineIPs); err == nil {
		updates["online_ips"] = string(b)
	}

	// 节流写入 SQLite servers 表：首次心跳、状态跃迁立即写库；常规心跳节流至 30s 一次，
	// 避免高频心跳（3-5s）打爆 SQLite 单连接池。
	needDBUpdate := conn.lastDBUpdate.IsZero() ||
		now.Sub(conn.lastDBUpdate) >= 30*time.Second ||
		stateChanged
	if needDBUpdate && h.DB != nil {
		conn.lastDBUpdate = now
		h.DB.Model(&models.Server{}).Where("id = ?", conn.ServerID).Updates(updates)
	}

	if needRepair {
		go h.repairDisk(conn.ServerID)
	}

	// 报警：状态跃迁才记一条系统审计
	if stateChanged {
		h.raiseXrayAlarm(conn.ServerID, prevXrayState, st.XrayState, st.XrayFailures, st.XrayLastError)
	}

	// 4. node_reports 采样落库（见 nodeReportSampleInterval）：
	// 监控指标行按固定间隔（默认 1 分钟）抽稀，写入窗口内的真实峰值与均值，零额外存储增长。
	h.flushNodeReport(conn, now)
}

// nodeStateInput 抽离出的节点状态/配置哈希公共输入（auth 首帧、node_event、旧 heartbeat 三处共用）。
type nodeStateInput struct {
	XrayState     string
	XrayLastError string
	XrayErrorAt   int64
	XrayFailures  int
	DiskHash      string
	RunningHash   string
}

// applyNodeState 统一处理 xray 状态字段更新、跃迁判定与磁盘偏离检测，避免多条信道逻辑分叉。
func (h *Hub) applyNodeState(conn *Conn, st nodeStateInput, updates map[string]any, now time.Time) (prevXrayState string, stateChanged bool, needRepair bool) {
	prevXrayState = conn.lastXrayState
	if st.XrayState != "" {
		if st.XrayState != conn.lastXrayState {
			stateChanged = true
			conn.lastXrayState = st.XrayState
		}
		updates["xray_state"] = st.XrayState
		updates["xray_failures"] = st.XrayFailures
		if st.XrayLastError != "" {
			errText := truncateRunes(st.XrayLastError, 500)
			if errText != conn.lastXrayError {
				stateChanged = true
				conn.lastXrayError = errText
			}
			updates["xray_last_error"] = errText
			if st.XrayErrorAt > 0 {
				updates["xray_error_at"] = time.Unix(st.XrayErrorAt, 0)
			}
		} else {
			// 新 agent 已上报 XrayState 且清空了 XrayLastError（重启成功或稳定运行过宽限期）：
			// 同步清空库内历史告警，避免已恢复的警告永久滞留面板（旧 agent 不带 XrayState 不会进入此分支）。
			if conn.lastXrayError != "" {
				stateChanged = true
				conn.lastXrayError = ""
			}
			updates["xray_last_error"] = ""
			updates["xray_error_at"] = nil
		}
	}
	if st.DiskHash != "" {
		updates["xray_disk_hash"] = st.DiskHash
		updates["xray_running_hash"] = st.RunningHash
		// 仅当节点上报的磁盘哈希与上次内存记录不一致时才查库判定偏离，避免高频帧打库
		if st.DiskHash != conn.lastDiskHash {
			conn.lastDiskHash = st.DiskHash
			if h.Config != nil {
				if pend, perr := h.Config.GetPending(conn.ServerID); perr == nil && pend != nil &&
					pend.Status == "pushed" && pend.AppliedHash != "" && st.DiskHash != pend.AppliedHash {
					if conn.beginDriftRepair(now) {
						needRepair = true
					}
				}
			}
		}
	}
	return prevXrayState, stateChanged, needRepair
}

// masterAdvertisedCaps 主控在 auth_ok.caps 中默认下发的能力集合。
var masterAdvertisedCaps = []string{
	protocol.CapTrafficAck,
	protocol.CapMetricsSplit,
	protocol.CapTelemetryV2,
}

func hasCap(caps []string, target string) bool {
	for _, c := range caps {
		if c == target {
			return true
		}
	}
	return false
}

// applyAuthMetadata 在 ServeWS 认证通过后同步落库并更新内存中的元数据与初始节点状态，
// 确保随后启动的 CAPusher / PushPending 已持有最新 agent_caps 与 xray_disk_hash。
// 返回 needRepair 交由调用方在 CertPusher/PushPending 之后串行触发 repairDisk，避免抢跑竞态。
// allowTelemetryV2 控制是否置位 conn.telemetryV2，确保主控移除 CapTelemetryV2 回滚时不会误丢弃旧 metrics 字段。
// 旧 agent 仅发送 node_id/secret 时本函数只写入 status=1 与 last_seen_at，与旧行为一致。
func (h *Hub) applyAuthMetadata(conn *Conn, auth protocol.AuthPayload, now time.Time, allowTelemetryV2 bool) (needRepair bool) {
	updates := map[string]any{
		"status":       1,
		"last_seen_at": now,
	}
	if auth.Version != "" {
		updates["agent_version"] = auth.Version
	}
	if len(auth.Caps) > 0 {
		updates["agent_caps"] = strings.Join(auth.Caps, ",")
	}
	if auth.XrayVersion != "" {
		updates["xray_version"] = auth.XrayVersion
	}
	if auth.BootID != "" {
		conn.bootID = auth.BootID
	}
	if allowTelemetryV2 && (hasCap(auth.Caps, protocol.CapTelemetryV2) || auth.XrayRunning != nil) {
		conn.telemetryV2.Store(true)
	}
	if auth.XrayRunning != nil {
		conn.xrayRunning.Store(*auth.XrayRunning)
		updates["xray_running"] = *auth.XrayRunning
		if !*auth.XrayRunning {
			updates["online_ips"] = "[]"
			conn.lastOnlineEmpty = true
		}
	}
	st := nodeStateInput{
		XrayState:     auth.XrayState,
		XrayLastError: auth.XrayLastError,
		XrayErrorAt:   auth.XrayErrorAt,
		XrayFailures:  auth.XrayFailures,
		DiskHash:      auth.DiskHash,
		RunningHash:   auth.RunningHash,
	}
	prevXrayState, stateChanged, repair := h.applyNodeState(conn, st, updates, now)

	if auth.BootID != "" || len(auth.NICs) > 0 || auth.XrayRunning != nil {
		h.upsertMetrics(conn.ServerID, func(m *NodeMetricsSnapshot) {
			if auth.BootID != "" {
				m.BootID = auth.BootID
			}
			if len(auth.NICs) > 0 {
				m.NICs = auth.NICs
			}
			if auth.XrayRunning != nil {
				m.XrayRunning = *auth.XrayRunning
				if !*auth.XrayRunning {
					m.OnlineUsers = 0
					m.OnlineIPs = nil
					m.UserRates = nil
				}
			}
			m.ReportedAt = now
		})
	}

	if h.DB != nil {
		conn.lastDBUpdate = now
		h.DB.Model(&models.Server{}).Where("id = ?", conn.ServerID).Updates(updates)
	}
	if stateChanged {
		h.raiseXrayAlarm(conn.ServerID, prevXrayState, st.XrayState, st.XrayFailures, st.XrayLastError)
	}
	return repair
}

// handleOnline 接收活跃用户遥测帧（telemetry_v2，默认 5s）：在线人数、在线 IP 快照与每用户速率。
func (h *Hub) handleOnline(conn *Conn, msg *protocol.Message) {
	if !h.isCurrentConn(conn) || conn.telemetryV2Disabled.Load() {
		return
	}
	var p protocol.OnlinePayload
	if err := msg.PayloadTo(&p); err != nil {
		return
	}
	now := time.Now()
	conn.touch()
	conn.telemetryV2.Store(true)

	onlineUsers := p.OnlineUsers
	if len(p.OnlineIPs) > 0 {
		onlineUsers = xray.CountDistinctOnlineUsers(p.OnlineIPs)
	}
	// 防迟到帧回灌：若 auth / node_event 已判定 xray 未运行，丢弃本帧非零在线数据。
	if !conn.xrayRunning.Load() {
		onlineUsers = 0
		p.OnlineIPs = nil
		p.UserRates = nil
	} else if onlineUsers == 0 {
		p.OnlineIPs = nil
	}

	h.upsertMetrics(conn.ServerID, func(m *NodeMetricsSnapshot) {
		m.OnlineUsers = onlineUsers
		m.OnlineIPs = p.OnlineIPs
		m.UserRates = p.UserRates
		m.OnlineAt = now
		m.ReportedAt = now
	})
	h.recordOnlineWindow(conn, onlineUsers)
	// 建连首帧若 online 早于 metrics 到达，不抢先写出 CPU/Mem/Disk 全 0 的半残监控行；
	// 等首帧 metrics 到达后由其一并落出首行完整 node_reports。
	if !conn.lastReportAt.IsZero() || conn.windowCPUCount > 0 {
		h.flushNodeReport(conn, now)
	}

	// 节流落库 servers.online_ips（30s 一次，避免高频帧给 SQLite 单连接池加压；已为空且仍为空时跳过重复空写）
	if h.DB != nil && (conn.lastOnlineDBUpdate.IsZero() || now.Sub(conn.lastOnlineDBUpdate) >= 30*time.Second) {
		isEmpty := len(p.OnlineIPs) == 0
		if !isEmpty || !conn.lastOnlineEmpty || conn.lastOnlineDBUpdate.IsZero() {
			conn.lastOnlineDBUpdate = now
			rawIPs := "[]"
			if !isEmpty {
				if b, err := json.Marshal(p.OnlineIPs); err == nil {
					rawIPs = string(b)
				}
			}
			conn.lastOnlineEmpty = isEmpty
			h.DB.Model(&models.Server{}).Where("id = ?", conn.ServerID).Update("online_ips", rawIPs)
		}
	}
}

// handleNodeEvent 接收节点 Xray 状态与配置哈希事件帧（telemetry_v2，变更即推 + 本地 60s 巡检有变才推）。
func (h *Hub) handleNodeEvent(conn *Conn, msg *protocol.Message) {
	if !h.isCurrentConn(conn) || conn.telemetryV2Disabled.Load() {
		return
	}
	var ev protocol.NodeEventPayload
	if err := msg.PayloadTo(&ev); err != nil {
		return
	}
	now := time.Now()
	conn.touch()
	conn.telemetryV2.Store(true)
	conn.xrayRunning.Store(ev.XrayRunning)

	h.upsertMetrics(conn.ServerID, func(m *NodeMetricsSnapshot) {
		m.XrayRunning = ev.XrayRunning
		if !ev.XrayRunning {
			m.OnlineUsers = 0
			m.OnlineIPs = nil
			m.UserRates = nil
		}
		m.ReportedAt = now
	})

	updates := map[string]any{
		"status":       1,
		"last_seen_at": now,
		"xray_running": ev.XrayRunning,
	}
	if ev.XrayVersion != "" {
		updates["xray_version"] = ev.XrayVersion
	}
	if !ev.XrayRunning {
		updates["online_ips"] = "[]"
		conn.lastOnlineEmpty = true
	}
	st := nodeStateInput{
		XrayState:     ev.XrayState,
		XrayLastError: ev.XrayLastError,
		XrayErrorAt:   ev.XrayErrorAt,
		XrayFailures:  ev.XrayFailures,
		DiskHash:      ev.DiskHash,
		RunningHash:   ev.RunningHash,
	}
	prevXrayState, stateChanged, needRepair := h.applyNodeState(conn, st, updates, now)

	// node_event 本身就是低频变更事件，收到即刻落库
	if h.DB != nil {
		conn.lastDBUpdate = now
		h.DB.Model(&models.Server{}).Where("id = ?", conn.ServerID).Updates(updates)
	}
	if needRepair {
		go h.repairDisk(conn.ServerID)
	}
	if stateChanged {
		h.raiseXrayAlarm(conn.ServerID, prevXrayState, st.XrayState, st.XrayFailures, st.XrayLastError)
	}
}

// recordFastWindow 快车道窗口聚合：CPU 均值累加、网速峰值、末次累计字节。
func (h *Hub) recordFastWindow(conn *Conn, cpu, rxRate, txRate float64, rxBytes, txBytes uint64) {
	if rxRate > conn.windowRxRateMax {
		conn.windowRxRateMax = rxRate
	}
	if txRate > conn.windowTxRateMax {
		conn.windowTxRateMax = txRate
	}
	conn.windowCPUSum += cpu
	conn.windowCPUCount++
	conn.windowRxBytes = rxBytes
	conn.windowTxBytes = txBytes
}

// recordMemDiskWindow 内存与磁盘窗口末值聚合（telemetry_v2 由 metrics 喂，旧模式由 heartbeat 喂）。
func (h *Hub) recordMemDiskWindow(conn *Conn, mem float64, memTotal uint64, disk float64, diskTotal uint64) {
	conn.windowMemLast = mem
	conn.windowMemTotal = memTotal
	conn.windowDiskLast = disk
	conn.windowDiskTotal = diskTotal
}

// recordOnlineWindow 在线人数窗口峰值聚合（telemetry_v2 由 online 喂，旧模式由 heartbeat 喂）。
func (h *Hub) recordOnlineWindow(conn *Conn, onlineUsers int) {
	if onlineUsers > conn.windowUsersMax {
		conn.windowUsersMax = onlineUsers
	}
}

// recordSlowWindow 慢车道窗口聚合（旧模式 heartbeat 使用）：内存/磁盘末值、在线人数峰值。
func (h *Hub) recordSlowWindow(conn *Conn, mem float64, memTotal uint64, disk float64, diskTotal uint64, onlineUsers int) {
	h.recordMemDiskWindow(conn, mem, memTotal, disk, diskTotal)
	h.recordOnlineWindow(conn, onlineUsers)
}

// recordConnWindow 连接数窗口聚合：整机 socket 数是瞬时量，取窗口末值（与内存/磁盘同口径）。
// 两条车道都会携带该字段，谁先到点谁的值进当前窗口；nil 表示该帧没上报，不覆盖已有值。
func (h *Hub) recordConnWindow(conn *Conn, cs *protocol.ConnStatsPayload) {
	if cs == nil {
		return
	}
	conn.windowConnEstablished = cs.TCPEstablished
	conn.windowConnTotal = cs.TCPTotal
	conn.windowConnUDP = cs.UDP
	conn.windowConnSeen = true
}

// flushNodeReport 到采样间隔就落一行 node_reports 并重置窗口（两条车道谁先到点谁写）。
// 统计口径按字段归属取值：CPU/网速/字节窗口由快车道喂，内存/磁盘/人数窗口由慢车道喂。
func (h *Hub) flushNodeReport(conn *Conn, now time.Time) {
	if now.Sub(conn.lastReportAt) < nodeReportSampleInterval {
		return
	}
	conn.lastReportAt = now
	rxRate := conn.windowRxRateMax
	txRate := conn.windowTxRateMax
	maxUsers := conn.windowUsersMax
	avgCPU := 0.0
	if conn.windowCPUCount > 0 {
		avgCPU = conn.windowCPUSum / float64(conn.windowCPUCount)
	}
	if h.DB != nil {
		report := &models.NodeReport{
			ServerID:    conn.ServerID,
			CPU:         avgCPU,
			Mem:         conn.windowMemLast,
			MemTotal:    conn.windowMemTotal,
			Disk:        conn.windowDiskLast,
			DiskTotal:   conn.windowDiskTotal,
			OnlineUsers: maxUsers,
			RxRate:      rxRate,
			TxRate:      txRate,
			RxBytes:     conn.windowRxBytes,
			TxBytes:     conn.windowTxBytes,
			ReportedAt:  now,
		}
		// 整窗没收到连接数（旧 agent / 非 Linux 节点）时三列保持 NULL：写 0 会与
		// 「确实没有连接」混为一谈，图表上就是一条假的归零线。
		if conn.windowConnSeen {
			established, total, udp := conn.windowConnEstablished, conn.windowConnTotal, conn.windowConnUDP
			report.ConnTCPEstablished, report.ConnTCPTotal, report.ConnUDP = &established, &total, &udp
		}
		_ = h.DB.Create(report).Error
	}

	// 重置窗口统计
	conn.windowRxRateMax = 0
	conn.windowTxRateMax = 0
	conn.windowCPUSum = 0
	conn.windowCPUCount = 0
	conn.windowUsersMax = 0
	conn.windowConnSeen = false
}

// isCurrentConn 判断 conn 是否仍是该服务器当前的有效连接（防旧连接关闭前滞后帧倒灌）。
// 未注册 conn（如单测直接调 handleHeartbeat/handleMetrics）放行，仅当注册表里已换成另一条连接时拒绝。
func (h *Hub) isCurrentConn(conn *Conn) bool {
	if conn == nil {
		return false
	}
	h.mu.RLock()
	cur, ok := h.conns[conn.ServerID]
	h.mu.RUnlock()
	if !ok {
		return true
	}
	return cur == conn
}

// loadNICBaselines 从分桶表恢复每个服务器的差分基线，并预加载服务器重置配置。
func (h *Hub) loadNICBaselines() {
	if h.DB == nil {
		return
	}
	loc := services.BusinessLocation(h.DB)
	h.nicMu.Lock()
	h.nicLoc = loc
	h.nicMu.Unlock()
	if h.DB.Migrator().HasTable(&models.Server{}) {
		var srvs []models.Server
		if err := h.DB.Select("id", "nic_reset_mode", "nic_reset_anchor", "nic_reset_days").Find(&srvs).Error; err == nil {
			h.nicMu.Lock()
			if h.nicConfigs == nil {
				h.nicConfigs = make(map[uint64]*models.Server, len(srvs))
			}
			for i := range srvs {
				cp := srvs[i]
				h.nicConfigs[cp.ID] = &cp
			}
			h.nicMu.Unlock()
		}
	}
	if !h.DB.Migrator().HasTable(&models.ServerNICTraffic{}) {
		return
	}
	var rows []models.ServerNICTraffic
	if err := h.DB.Raw(`SELECT d.* FROM server_nic_traffic d
		JOIN (SELECT server_id, MAX(bucket_start) AS mb FROM server_nic_traffic GROUP BY server_id) x
		ON d.server_id = x.server_id AND d.bucket_start = x.mb`).Scan(&rows).Error; err != nil {
		log.Printf("nodegate: 读取网卡流量基线失败: %v", err)
		return
	}
	h.nicMu.Lock()
	defer h.nicMu.Unlock()
	if h.nicAcc == nil {
		h.nicAcc = make(map[uint64]*nicAccumulator)
	}
	for _, r := range rows {
		base, ok := services.DecodeNICBaseline(r.BaselineJSON)
		if !ok {
			continue
		}
		h.nicAcc[r.ServerID] = &nicAccumulator{
			baseline: base,
			pending:  make(map[int64]*nicDeltaPair),
		}
	}
}

// ReloadNICConfig 刷新内存缓存的服务器重置规则（编辑服务器保存后调用）。
func (h *Hub) ReloadNICConfig(serverID uint64) {
	if h.DB == nil {
		return
	}
	var srv models.Server
	if err := h.DB.Select("id", "nic_reset_mode", "nic_reset_anchor", "nic_reset_days").
		First(&srv, serverID).Error; err != nil {
		return
	}
	h.nicMu.Lock()
	if h.nicConfigs == nil {
		h.nicConfigs = make(map[uint64]*models.Server)
	}
	h.nicConfigs[serverID] = &srv
	h.nicMu.Unlock()
}

func (h *Hub) nicConfigFor(serverID uint64) *models.Server {
	h.nicMu.Lock()
	cfg := h.nicConfigs[serverID]
	h.nicMu.Unlock()
	if cfg != nil || h.DB == nil {
		return cfg
	}
	h.ReloadNICConfig(serverID)
	h.nicMu.Lock()
	cfg = h.nicConfigs[serverID]
	h.nicMu.Unlock()
	return cfg
}

func (h *Hub) nicLocation() *time.Location {
	h.nicMu.Lock()
	loc := h.nicLoc
	h.nicMu.Unlock()
	if loc != nil {
		return loc
	}
	if h.DB == nil {
		return time.UTC
	}
	loc = services.BusinessLocation(h.DB)
	h.nicMu.Lock()
	h.nicLoc = loc
	h.nicMu.Unlock()
	return loc
}

// accumulateNIC 在指标帧上累计网卡字节差分（按单口基线 + boot_id 防暴涨，并即时落到精确桶起点）。
//
// 快车道连接只由 metrics 帧调用；旧 agent（无快车道）由心跳调用——与 recordFastWindow
// 的归属完全一致，两处都调会双计。
func (h *Hub) accumulateNIC(serverID uint64, now time.Time, bootID string, counters []protocol.NICCounter, legacyRx, legacyTx uint64) {
	if len(counters) == 0 && legacyRx == 0 && legacyTx == 0 {
		return
	}
	loc := h.nicLocation()
	cfg := h.nicConfigFor(serverID)
	bucketStart := services.NICBucketStart(now, cfg, loc)

	h.nicMu.Lock()
	defer h.nicMu.Unlock()
	if h.nicAcc == nil {
		h.nicAcc = make(map[uint64]*nicAccumulator)
	}
	a := h.nicAcc[serverID]
	if a == nil {
		a = &nicAccumulator{pending: make(map[int64]*nicDeltaPair)}
		h.nicAcc[serverID] = a
	}
	if a.pending == nil {
		a.pending = make(map[int64]*nicDeltaPair)
	}
	drx, dtx := services.ComputeNICDelta(&a.baseline, bootID, counters, legacyRx, legacyTx)
	if drx == 0 && dtx == 0 {
		return
	}
	p := a.pending[bucketStart]
	if p == nil {
		p = &nicDeltaPair{}
		a.pending[bucketStart] = p
	}
	p.rx += drx
	p.tx += dtx
}

// maybeFlushNIC 到落库周期就写入；watchdog 15s tick 调用。
func (h *Hub) maybeFlushNIC(now time.Time) {
	if now.Sub(h.lastNICFlush) < nicFlushInterval {
		return
	}
	h.flushNIC(now)
}

// flushNIC 把各服务器的待落库分桶增量写入 server_nic_traffic。
//
// 一致性要点：
//   - 先在锁内取快照（每个 (server, bucketStart) 的增量 + 同一时刻的基线快照），DB 写在锁外；
//   - 写入成功后只扣掉快照部分：期间新到的帧留在 pending，下一轮再写；
//   - 写入失败不扣 pending，下一 tick 重试。
func (h *Hub) flushNIC(now time.Time) {
	h.nicFlushMu.Lock()
	defer h.nicFlushMu.Unlock()
	if h.DB == nil {
		h.lastNICFlush = now
		return
	}
	// 每轮落库顺带刷新业务时区缓存，确保设置页改时区后最多 1 分钟生效，同时快车道保持 0 DB 读。
	freshLoc := services.BusinessLocation(h.DB)
	h.nicMu.Lock()
	h.nicLoc = freshLoc
	h.nicMu.Unlock()

	type item struct {
		serverID     uint64
		bucketStart  int64
		rx, tx       int64
		baselineJSON string
	}
	var items []item
	h.nicMu.Lock()
	for sid, a := range h.nicAcc {
		if len(a.pending) == 0 {
			continue
		}
		var maxBucket int64
		for bStart, p := range a.pending {
			if p.rx == 0 && p.tx == 0 {
				continue
			}
			if bStart > maxBucket {
				maxBucket = bStart
			}
		}
		baseJSON := services.EncodeNICBaseline(a.baseline)
		for bStart, p := range a.pending {
			if p.rx == 0 && p.tx == 0 {
				continue
			}
			bj := ""
			if bStart == maxBucket {
				bj = baseJSON
			}
			items = append(items, item{
				serverID:     sid,
				bucketStart:  bStart,
				rx:           p.rx,
				tx:           p.tx,
				baselineJSON: bj,
			})
		}
	}
	h.nicMu.Unlock()
	if len(items) == 0 {
		h.lastNICFlush = now
		return
	}

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		for _, it := range items {
			row := models.ServerNICTraffic{
				ServerID:     it.serverID,
				BucketStart:  it.bucketStart,
				RxBytes:      it.rx,
				TxBytes:      it.tx,
				BaselineJSON: it.baselineJSON,
			}
			var doUpdates clause.Set
			if tx.Dialector != nil && tx.Dialector.Name() == "mysql" {
				assigns := map[string]any{
					"rx_bytes":   gorm.Expr("server_nic_traffic.rx_bytes + VALUES(rx_bytes)"),
					"tx_bytes":   gorm.Expr("server_nic_traffic.tx_bytes + VALUES(tx_bytes)"),
					"updated_at": gorm.Expr("VALUES(updated_at)"),
				}
				if it.baselineJSON != "" {
					assigns["baseline_json"] = gorm.Expr("VALUES(baseline_json)")
				}
				doUpdates = clause.Assignments(assigns)
			} else {
				assigns := map[string]any{
					"rx_bytes":   gorm.Expr("rx_bytes + excluded.rx_bytes"),
					"tx_bytes":   gorm.Expr("tx_bytes + excluded.tx_bytes"),
					"updated_at": gorm.Expr("excluded.updated_at"),
				}
				if it.baselineJSON != "" {
					assigns["baseline_json"] = gorm.Expr("excluded.baseline_json")
				}
				doUpdates = clause.Assignments(assigns)
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "server_id"}, {Name: "bucket_start"}},
				DoUpdates: doUpdates,
			}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("nodegate: 网卡流量分桶落库失败（下轮重试）: %v", err)
		return
	}

	h.nicMu.Lock()
	for _, it := range items {
		if a := h.nicAcc[it.serverID]; a != nil {
			if p := a.pending[it.bucketStart]; p != nil {
				p.rx -= it.rx
				p.tx -= it.tx
				if p.rx == 0 && p.tx == 0 {
					delete(a.pending, it.bucketStart)
				}
			}
		}
	}
	h.nicMu.Unlock()
	h.lastNICFlush = now
}

// ForgetNIC 服务器删除时清掉内存累计器与重置配置缓存（账本行由 API 在同一事务里删除）。
func (h *Hub) ForgetNIC(serverID uint64) {
	h.nicMu.Lock()
	delete(h.nicAcc, serverID)
	delete(h.nicConfigs, serverID)
	h.nicMu.Unlock()
}

// upsertMetrics 在内存快照上就地更新指定节点（快/慢车道各写各的字段，互不清空）。
// 读侧（GetLatestMetrics/GetAllLatestMetrics）在 RLock 下整结构拷贝，因此就地改写安全；
// 切片字段（OnlineIPs/UserRates）每帧整体替换、从不原地修改，拷贝共享底层数组也不会撕裂。
func (h *Hub) upsertMetrics(serverID uint64, mutate func(*NodeMetricsSnapshot)) {
	h.metricsMu.Lock()
	defer h.metricsMu.Unlock()
	if h.latestMetrics == nil {
		h.latestMetrics = make(map[uint64]*NodeMetricsSnapshot)
	}
	m := h.latestMetrics[serverID]
	if m == nil {
		m = &NodeMetricsSnapshot{ServerID: serverID}
		h.latestMetrics[serverID] = m
	}
	mutate(m)
}

// handleMetrics 接收整机实时资源指标帧（CPU / 内存 / 磁盘 / 网速 / 连接数 / 网卡计数）。
// - 旧 metrics_split 模式：只写内存快照与快窗口，不写 servers 表（慢字段与 last_seen_at 仍由心跳维护）；
// - telemetry_v2 模式：一并更新内存/磁盘与慢窗口，并接管 servers.last_seen_at 与连接数的 30s 节流落库，
//   不覆盖由 online 维护的 UserRates 和由 auth/node_event 维护的 XrayRunning。
func (h *Hub) handleMetrics(conn *Conn, msg *protocol.Message) {
	if !h.isCurrentConn(conn) {
		return
	}
	var m protocol.MetricsPayload
	if err := msg.PayloadTo(&m); err != nil {
		return
	}
	now := time.Now()
	conn.touch()
	conn.metricsLane.Store(true) // 首帧即宣告本连接走快车道，心跳从此只写慢字段
	if m.BootID != "" {
		conn.bootID = m.BootID
	}
	v2 := conn.telemetryV2.Load()
	hasMemDisk := v2 || m.MemTotal > 0 || m.DiskTotal > 0

	h.upsertMetrics(conn.ServerID, func(s *NodeMetricsSnapshot) {
		s.CPU = m.CPU
		s.RxRate = m.RxRate
		s.TxRate = m.TxRate
		s.RxBytes = m.RxBytes
		s.TxBytes = m.TxBytes
		if hasMemDisk {
			s.Mem = m.Mem
			s.MemTotal = uint64(m.MemTotal)
			s.Disk = m.Disk
			s.DiskTotal = uint64(m.DiskTotal)
		}
		if !v2 {
			s.XrayRunning = m.XrayRunning
			s.UserRates = m.UserRates
		}
		if m.Conns != nil {
			s.Conns = m.Conns
		} else if !v2 {
			s.Conns = nil
		}
		if m.BootID != "" {
			s.BootID = m.BootID
		}
		s.MetricsAt = now
		if v2 {
			s.ReportedAt = now
		}
	})
	h.recordFastWindow(conn, m.CPU, m.RxRate, m.TxRate, m.RxBytes, m.TxBytes)
	if hasMemDisk {
		h.recordMemDiskWindow(conn, m.Mem, uint64(m.MemTotal), m.Disk, uint64(m.DiskTotal))
	}
	h.recordConnWindow(conn, m.Conns)
	bootID := m.BootID
	if bootID == "" {
		bootID = conn.bootID
	}
	h.accumulateNIC(conn.ServerID, now, bootID, m.NICCounters, m.RxBytes, m.TxBytes)

	// telemetry_v2 下已停发周期 heartbeat：由 metrics 接管 servers.last_seen_at 与连接数的 30s 节流落库。
	if v2 && h.DB != nil && (conn.lastDBUpdate.IsZero() || now.Sub(conn.lastDBUpdate) >= 30*time.Second) {
		conn.lastDBUpdate = now
		updates := map[string]any{
			"status":       1,
			"last_seen_at": now,
		}
		if m.Conns != nil {
			updates["conn_tcp_established"] = m.Conns.TCPEstablished
			updates["conn_tcp_total"] = m.Conns.TCPTotal
			updates["conn_udp"] = m.Conns.UDP
		}
		h.DB.Model(&models.Server{}).Where("id = ?", conn.ServerID).Updates(updates)
	}
	h.flushNodeReport(conn, now)
}

// RefreshNICs 通过按需 get_status 拉取节点最新网卡清单与 boot_id 并刷新内存快照（如改完统计网卡后调用）。
func (h *Hub) RefreshNICs(serverID uint64) {
	if !h.IsOnline(serverID) {
		return
	}
	res, err := h.Ask(serverID, protocol.MsgGetStatus, nil, AskTimeout)
	if err != nil || res == nil || !res.OK {
		return
	}
	h.CacheStatusData(serverID, res.Data)
}

// CacheStatusData 将 get_status 回执中的网卡清单与 boot_id 同步进内存快照，供列表/详情页即时展示。
func (h *Hub) CacheStatusData(serverID uint64, data any) {
	if data == nil {
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	var sd protocol.StatusData
	if err := json.Unmarshal(raw, &sd); err != nil {
		return
	}
	if len(sd.NICs) == 0 && sd.BootID == "" {
		return
	}
	h.upsertMetrics(serverID, func(m *NodeMetricsSnapshot) {
		if len(sd.NICs) > 0 {
			m.NICs = sd.NICs
		}
		if sd.BootID != "" {
			m.BootID = sd.BootID
		}
	})
}

func (h *Hub) handleResult(msg *protocol.Message) {
	if msg.ID == "" {
		return
	}
	var res protocol.ResultPayload
	_ = msg.PayloadTo(&res)
	h.mu.Lock()
	req, ok := h.pending[msg.ID]
	if ok {
		delete(h.pending, msg.ID)
	}
	h.mu.Unlock()
	if ok && req != nil && req.ch != nil {
		select {
		case req.ch <- &res:
		default:
		}
	}
}

// Disconnect 主动断开指定服务器的 WebSocket 连接（如删除服务器或重置密钥时调用）。
func (h *Hub) Disconnect(serverID uint64) {
	h.mu.Lock()
	conn, ok := h.conns[serverID]
	h.mu.Unlock()
	if ok && conn != nil {
		conn.closeSafe()
	}
}

// writePump 从 Send 通道写消息。
func (h *Hub) writePump(conn *Conn) {
	ticker := time.NewTicker(PingPeriod)
	defer ticker.Stop()
	for {
		select {
		case data, ok := <-conn.Send:
			if !ok {
				_ = conn.WS.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			_ = conn.WS.SetWriteDeadline(time.Now().Add(WriteTimeout))
			if err := conn.WS.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-conn.done:
			return
		case <-ticker.C:
			_ = conn.WS.SetWriteDeadline(time.Now().Add(WriteTimeout))
			if err := conn.WS.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (h *Hub) writeRaw(ws *websocket.Conn, typ, id string, payload any) error {
	data, err := protocol.Encode(typ, id, payload)
	if err != nil {
		return err
	}
	_ = ws.SetWriteDeadline(time.Now().Add(WriteTimeout))
	return ws.WriteMessage(websocket.TextMessage, data)
}

// IsOnline 节点是否在线（连接存在且心跳新鲜）。
func (h *Hub) IsOnline(serverID uint64) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	conn, ok := h.conns[serverID]
	if !ok {
		return false
	}
	return time.Since(time.Unix(conn.LastSeen.Load(), 0)) < HeartbeatTimeout
}

// Send 向节点发送消息（不等待回执）。
func (h *Hub) Send(serverID uint64, msg []byte) error {
	h.mu.RLock()
	conn, ok := h.conns[serverID]
	h.mu.RUnlock()
	if !ok {
		return errors.New("服务器离线")
	}
	select {
	case conn.Send <- msg:
		return nil
	case <-time.After(WriteTimeout):
		return errors.New("服务器发送超时")
	}
}

// Ask 向节点发送指令并等待 result 回执（带超时）。
func (h *Hub) Ask(serverID uint64, typ string, payload any, timeout time.Duration) (*protocol.ResultPayload, error) {
	id := util.RandomID(8)
	ch := make(chan *protocol.ResultPayload, 1)
	req := &pendingReq{serverID: serverID, ch: ch}
	h.mu.Lock()
	h.pending[id] = req
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.pending, id)
		h.mu.Unlock()
	}()

	data, err := protocol.Encode(typ, id, payload)
	if err != nil {
		return nil, err
	}
	if err := h.Send(serverID, data); err != nil {
		return nil, err
	}
	select {
	case res := <-ch:
		return res, nil
	case <-time.After(timeout):
		return nil, errors.New("等待服务器回执超时")
	}
}

func (h *Hub) serverPushLock(serverID uint64) *sync.Mutex {
	v, _ := h.pushLocks.LoadOrStore(serverID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func (h *Hub) serverSyncLock(serverID uint64) *sync.Mutex {
	v, _ := h.syncLocks.LoadOrStore(serverID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// PushPending 若存在待推送配置且节点在线，则下发并标记已推送（非阻塞，调用方用 goroutine）。
// 按 serverID 串行化：避免 ServeWS / 定时补推 / API 编辑同时对同一节点并发发起冷推。
// 2026-08-31：失败路径补日志——此前 Ask 出错/节点拒绝均静默，生成后"没推送"无从诊断。
func (h *Hub) PushPending(serverID uint64) {
	if h.Config == nil {
		return
	}
	pmu := h.serverPushLock(serverID)
	pmu.Lock()
	defer pmu.Unlock()
	p, err := h.Config.GetPending(serverID)
	if err != nil {
		log.Printf("nodegate: 读取待推送配置失败 (server=%d): %v", serverID, err)
		return
	}
	if p == nil || p.Status == "pushed" {
		return
	}
	if !h.IsOnline(serverID) {
		log.Printf("nodegate: 节点 %d 离线，配置待推送（上线时由 ServeWS 自动补推）", serverID)
		h.recordPushFailure(p.ID, "服务器离线，等待上线自动补推")
		return
	}
	// 配置可能引用节点本地的 CA 证书文件（certificateFile）：推送前先补齐，
	// 保证 agent 落盘发生在 xray -test/重启之前。旧 agent 无此能力，生成侧走内联 PEM。
	if h.CAPusher != nil {
		h.CAPusher(serverID)
	}
	// P1b：推送前现场重算待推内容（见 refreshPending）
	p = h.refreshPending(serverID, p)
	if p == nil || p.Status == "pushed" {
		return
	}
	// 配置可能引用节点本地的托管服务端证书文件（/etc/xray/certs/cert-<id>/{fullchain,key}.pem）：
	// 必须在发送 MsgPushConfig 之前同步推齐并拿到节点落盘确认。
	// 若证书下发失败，直接暂缓本次配置推送（xray -test 不校验本地证书文件存在性，放行必导致停服后启动失败）。
	if h.CertSyncer != nil {
		if err := h.CertSyncer(serverID, p.ConfigJSON); err != nil {
			failure := truncateRunes("证书下发失败，暂缓推送配置: "+err.Error(), 500)
			if failure != p.LastError {
				log.Printf("nodegate: 节点 %d %s（保留待推送）", serverID, failure)
			}
			h.recordPushFailure(p.ID, failure)
			return
		}
	}
	res, err := h.Ask(serverID, protocol.MsgPushConfig, protocol.PushConfigPayload{ConfigJSON: p.ConfigJSON}, AskTimeout)
	if err != nil {
		log.Printf("nodegate: 推送配置失败 (server=%d): %v（保留待推送）", serverID, err)
		h.recordPushFailure(p.ID, err.Error())
		return
	}
	if res == nil || !res.OK {
		msg := "无回执"
		if res != nil && res.Error != "" {
			msg = res.Error
		}
		// 同一原因会按补推周期反复出现（如节点对同一份配置的冷却拒绝），原因未变化时不再刷日志；
		// 面板仍展示原因与累计失败次数。比较前先按列宽截断，否则超长原因会每轮都判为"变了"。
		failure := truncateRunes("服务器拒绝: "+msg, 500)
		if failure != p.LastError {
			log.Printf("nodegate: 节点 %d 拒绝推送的配置: %s（保留待推送）", serverID, msg)
		}
		h.recordPushFailure(p.ID, failure)
		return
	}
	marked, merr := h.Config.MarkPushedIfSame(p.ID, p.ConfigJSON)
	if merr != nil {
		log.Printf("nodegate: 标记已推送失败 (server=%d): %v", serverID, merr)
		return
	}
	if marked {
		log.Printf("nodegate: 已自动推送配置到节点 %d", serverID)
		// 记账：主控记录的「节点磁盘内容」= 刚推送的这份（面板据此对账 disk_hash）
		if aerr := h.Config.MarkApplied(serverID, p.ConfigJSON); aerr != nil {
			log.Printf("nodegate: 记录已应用配置失败 (server=%d): %v", serverID, aerr)
		}
		// 冷推把「生成那一刻」的用户集写进了 xray，而推送前后可能已有新的用户变更走热更
		// 下发过（热更先到、冷推后到 → 旧用户集覆盖了 xray）。补一次热更把最新用户集打回去，
		// 消灭这个竞态残留窗口。异步执行：它要再走一次 Ask（最长 30s），不能拖住调用方。
		go func(id uint64) {
			if err := h.SyncUsers(id); err != nil {
				log.Printf("nodegate: 冷推成功后补热更失败 (server=%d): %v", id, err)
			}
		}(serverID)
		// 新配置已确认生效后再异步回收节点上不再被引用的托管证书目录，避免换证/解绑时
		// 提前删掉旧证书导致运行中或回滚失败。
		if h.CertGC != nil {
			go h.CertGC(serverID)
		}
	} else {
		// 推送期间 pending 已被更新（如用户编辑/每小时校准），保持 pending 待下一轮推送
		log.Printf("nodegate: 节点 %d 推送成功但 pending 内容已被更新，保留待推送", serverID)
	}
}

// refreshPending 推送前现场重算待推内容并返回「本次要推的那一份」。
//
// 为什么必须重算（P1b）：待推内容冻结于 SavePending 那一刻，而用户变更只走热更、从不更新它
// —— 推送被延迟（节点离线 / 冷却拒绝 / 环境故障）期间被删 / 被封 / 超期的用户仍留在里面，
// 冷推成功就把他们"复活"（能连、照常计费）。Generate 是确定的纯函数，重算即得当前用户集。
//
// 写回用内容 CAS（SavePendingIfSame）：重算期间若来了新编辑，替换会失败，此时改用最新内容
// 推送，绝不覆盖它。任何一步失败都退回已保存的内容——重算失败不该让推送停摆。
func (h *Hub) refreshPending(serverID uint64, p *models.PendingConfig) *models.PendingConfig {
	fresh, err := h.Config.Generate(serverID)
	if err != nil {
		log.Printf("nodegate: 推送前重算配置失败 (server=%d)，改用已保存内容: %v", serverID, err)
		return p
	}
	if fresh == p.ConfigJSON {
		return p
	}
	ok, serr := h.Config.SavePendingIfSame(serverID, p.ConfigJSON, fresh)
	switch {
	case serr != nil:
		log.Printf("nodegate: 保存重算后的配置失败 (server=%d): %v", serverID, serr)
	case ok:
		log.Printf("nodegate: 推送前重算发现待推内容已陈旧（用户集有变更），改用新内容 (server=%d)", serverID)
		p.ConfigJSON = fresh
	default:
		if np, nerr := h.Config.GetPending(serverID); nerr == nil && np != nil {
			log.Printf("nodegate: 重算期间待推内容被新编辑覆盖，改用最新内容 (server=%d)", serverID)
			return np
		}
	}
	return p
}

// sameBusinessTagSet 比较两个入站 tag 集合的业务入站是否一致（忽略面板固定内建的 "api" 入站）。
func sameBusinessTagSet(a, b map[string]bool) bool {
	count := func(m map[string]bool) int {
		n := 0
		for k := range m {
			if k != "" && k != "api" {
				n++
			}
		}
		return n
	}
	if count(a) != count(b) {
		return false
	}
	for k := range a {
		if k == "" || k == "api" {
			continue
		}
		if !b[k] {
			return false
		}
	}
	return true
}

// buildSyncPayload 组装热更负载：用户集（按已生效结构过滤）+ 可选的整份配置（顺带落盘）。
// 拆出来是为了让「按 tags(S_a) 过滤」与「何时附带配置」这两条不变量有独立的回归用例
// （它们一旦退化，表现是整批同步中断或磁盘悄悄滞后，都不是一眼能看出来的）。
func (h *Hub) buildSyncPayload(serverID uint64) (protocol.SyncUsersPayload, error) {
	payload, _, err := h.buildSyncPlan(serverID)
	return payload, err
}

// buildSyncPlan 在组装热更负载的同时检测 SYNCED 期是否发生入站结构变化（例如入站配额耗尽/重置、
// 到期/恢复导致入站集合增减）。一旦检测到结构漂移，返回 coldPushCfg 交由 SyncUsers 升级为冷推重启，
// 绝不把带新结构的配置塞给 WriteConfigIfValid 静默改盘。
func (h *Hub) buildSyncPlan(serverID uint64) (protocol.SyncUsersPayload, string, error) {
	usersMap, err := h.Config.GetValidUsers(serverID)
	if err != nil {
		return protocol.SyncUsersPayload{}, "", err
	}
	// 不变量 I3：热更只使用「已生效结构 S_a」里的 tag。SYNCED 期由 GetValidUsers 的入站
	// 可用性过滤保证与运行中结构同源；PENDING 期新结构里的新入站还不存在于运行中的 xray，
	// 带着它下发会 handler not found 并整批中断（含末尾的 tag 清理）——恰恰砸在
	// 「结构变更卡住、用户变更更要紧」的场景上。取不到 S_a（无待推送行）时不过滤。
	appliedTags, hasAppliedTags := h.Config.AppliedTags(serverID)
	if hasAppliedTags {
		for tag := range usersMap {
			if !appliedTags[tag] {
				delete(usersMap, tag)
			}
		}
	}
	payload := protocol.SyncUsersPayload{Users: usersMap}
	// 不变量 I2：节点处于 SYNCED（无待生效结构）时附带现场生成的整份配置（= materialize(S_a,U)），
	// 节点在热更成功后把它落盘 —— 磁盘于是恒等于运行中配置的快照，节点重启（自愈/开机/手动）
	// 不会把用户集回退到上一次冷更。PENDING 期间不附带：磁盘不能留下未经验证的结构。
	// 内容与「主控记录的磁盘内容」一致且节点磁盘未偏离时不附带，避免让节点反复写盘 + 跑 -test。
	if synced, ok := h.Config.SyncedConfig(serverID); ok {
		if hasAppliedTags {
			syncedTags := services.ParseInboundTags(synced)
			if !sameBusinessTagSet(syncedTags, appliedTags) {
				// SYNCED 期现场生成的入站 tag 集合与已生效结构不一致（结构已漂移）：
				// 禁止通过 WriteConfigIfValid 静默落盘，改为升级冷推重启。
				return payload, synced, nil
			}
		}
		applied := h.Config.AppliedConfig(serverID)
		diskHash := ""
		if h.DB != nil {
			var srv models.Server
			if err := h.DB.Select("xray_disk_hash").First(&srv, serverID).Error; err == nil {
				diskHash = srv.XrayDiskHash
			}
		}
		// 满足任一条件时附带整份配置修复磁盘：
		// 1. 主控记录的磁盘内容与现场重算不同（用户集有变更）
		// 2. 节点实际磁盘哈希与期望哈希不符（第三方改盘 / 落盘静默失败 / .good 回退触发磁盘偏离）
		if synced != applied || (diskHash != "" && diskHash != services.ContentHash(synced)) {
			payload.ConfigJSON = synced
		}
	}
	return payload, "", nil
}

// truncateRunes 按 rune 截断，避免切断多字节字符（模型列宽以字符计）。
func truncateRunes(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n])
}

// raiseXrayAlarm xray 状态跃迁报警（2026-09-21）：只在"进入 failed"（连续失败达上限、
// 节点已停止自动拉起）与"failed → running"（已恢复）两个跃迁上记一条 system 审计 +
// 主控日志，不按心跳刷屏。面板审计页「服务器」分类可见。
func (h *Hub) raiseXrayAlarm(serverID uint64, prevState, curState string, failures int, lastErr string) {
	if prevState == curState || h.DB == nil {
		return
	}
	var srv models.Server
	if err := h.DB.Select("id", "name").First(&srv, serverID).Error; err != nil {
		return
	}
	var action, detail string
	var status int
	switch {
	case curState == "failed":
		action = "servers.xray_start_failed"
		status = 500
		detail = fmt.Sprintf("服务器「%s」(#%d) xray 连续 %d 次启动失败，已停止自动拉起：%s",
			srv.Name, serverID, failures, lastErr)
	case prevState == "failed" && curState == "running":
		action = "servers.xray_recovered"
		status = 200
		detail = fmt.Sprintf("服务器「%s」(#%d) xray 已恢复运行", srv.Name, serverID)
	default:
		return
	}
	log.Printf("nodegate: %s", detail)
	_ = h.DB.Create(&models.AuditLog{
		OperatorType: "system",
		Action:       action,
		Category:     models.AuditCategory(action),
		TargetType:   "server",
		TargetID:     srv.ID,
		TargetName:   srv.Name,
		Status:       status,
		Detail:       detail,
		CreatedAt:    time.Now(),
	}).Error
}

// recordPushFailure 记录一次配置推送失败：last_error/attempts/last_attempt_at 落到
// PendingConfig 行上，面板"待推送"旁直接展示原因，不必翻主控日志。失败不改变 pending 状态。
func (h *Hub) recordPushFailure(pendingID uint64, reason string) {
	reason = truncateRunes(reason, 500) // 与模型列宽一致，防 agent 回执里的配置报错细节超长
	if err := h.DB.Model(&models.PendingConfig{}).Where("id = ?", pendingID).
		Updates(map[string]any{
			"last_error":      reason,
			"attempts":        gorm.Expr("attempts + 1"),
			"last_attempt_at": time.Now(),
		}).Error; err != nil {
		log.Printf("nodegate: 记录推送失败状态出错 (pending=%d): %v", pendingID, err)
	}
}

// SyncUsers 计算指定节点最新有效用户并发送 MsgSyncUsers。
// 按 serverID 串行化：防止 ServeWS / SyncUsersToAll / handleTrafficReport / watchdog 并发下发导致旧用户快照覆盖新快照。
func (h *Hub) SyncUsers(serverID uint64) error {
	if h.Config == nil {
		return errors.New("配置服务未初始化")
	}
	smu := h.serverSyncLock(serverID)
	smu.Lock()
	payload, coldPushCfg, err := h.buildSyncPlan(serverID)
	if err != nil {
		smu.Unlock()
		return err
	}
	if coldPushCfg != "" {
		if serr := h.Config.SavePending(serverID, coldPushCfg); serr != nil {
			smu.Unlock()
			return serr
		}
		log.Printf("nodegate: 节点 %d 热更检测到入站结构变化，自动升级为冷推重启", serverID)
		// 释放 syncLock 后再执行冷推，避免与冷推成功后的异步补热更产生锁序环路。
		smu.Unlock()
		h.PushPending(serverID)
		return nil
	}
	defer smu.Unlock()
	res, err := h.Ask(serverID, protocol.MsgSyncUsers, payload, AskTimeout)
	if err != nil {
		return err
	}
	if res != nil && !res.OK {
		return errors.New(res.Error)
	}
	// 落盘成功 → 记账：主控记录的「节点磁盘内容」跟上，面板据此发现磁盘偏离
	// （第三方改过 / 落盘静默失败）。失败只记日志，不影响本次热更的结论。
	if payload.ConfigJSON != "" {
		prevApplied := h.Config.AppliedConfig(serverID)
		if ok, err := h.Config.MarkAppliedIfSame(serverID, prevApplied, payload.ConfigJSON); err != nil {
			log.Printf("nodegate: 记录热更落盘内容失败 (server=%d): %v", serverID, err)
		} else if !ok {
			log.Printf("nodegate: 热更落盘内容已被较新的变更更新，跳过旧版本记账 (server=%d)", serverID)
		}
	}
	h.mu.RLock()
	if c, ok := h.conns[serverID]; ok {
		c.usersSynced.Store(true)
	}
	h.mu.RUnlock()
	return nil
}

// repairDisk 冷推整份配置修复磁盘偏离。
//
// 为什么不能走 SyncUsers（2026-11-15 迁移事故）：热更的前提是「节点运行中的结构 = 主控以为
// 的结构」。磁盘偏离恰恰意味着这个前提不成立（迁移换机、第三方改盘、回退 .good），此时热更
// 必然 handler not found，而 agent 端热更失败会整条 return，连「顺带落盘」的整份配置也一并
// 丢掉——self-heal 变成死循环。因此这里重建待推送行走真正的冷推（节点侧 Stop+Start），
// 失败由看门狗每 2 分钟的待推送补推循环兜底。
func (h *Hub) repairDisk(serverID uint64) {
	if h.Config == nil {
		return
	}
	p, err := h.Config.GetPending(serverID)
	if err != nil || p == nil || p.Status != "pushed" {
		// 无待推送行或已有更新的待推送（编辑并发）时交给正常流程，不抢它的内容
		return
	}
	cfg, err := h.Config.Generate(serverID)
	if err != nil {
		log.Printf("nodegate: 磁盘偏离修复生成配置失败 (server=%d): %v", serverID, err)
		return
	}
	ok, serr := h.Config.SavePendingIfSame(serverID, p.ConfigJSON, cfg)
	switch {
	case serr != nil:
		log.Printf("nodegate: 磁盘偏离修复保存待推送失败 (server=%d): %v", serverID, serr)
		return
	case !ok:
		log.Printf("nodegate: 磁盘偏离修复期间待推内容被新编辑覆盖，交由正常推送 (server=%d)", serverID)
		return
	}
	log.Printf("nodegate: 节点 %d 磁盘配置偏离，改为冷推整份配置修复", serverID)
	h.PushPending(serverID)
}

// SyncUsersToAll 广播给所有在线节点增量/全量同步最新用户列表（非阻塞）。
// 广播前将所有在线连接的 usersSynced 标志置为 false，若异步下发失败将由看门狗 2 分钟重试兜底。
func (h *Hub) SyncUsersToAll() {
	h.syncUsersToAll(nil)
}

func (h *Hub) syncUsersToAll(onDone func(allOK bool)) {
	h.mu.RLock()
	var conns []*Conn
	for _, c := range h.conns {
		c.usersSynced.Store(false)
		conns = append(conns, c)
	}
	h.mu.RUnlock()

	if len(conns) == 0 {
		if onDone != nil {
			onDone(true)
		}
		return
	}

	var wg sync.WaitGroup
	var failed atomic.Bool
	for _, c := range conns {
		wg.Add(1)
		go func(conn *Conn) {
			defer wg.Done()
			if err := h.SyncUsers(conn.ServerID); err != nil {
				failed.Store(true)
				log.Printf("nodegate: 向节点 %d 动态同步用户失败: %v（将由看门狗自动重试）", conn.ServerID, err)
			}
		}(c)
	}
	if onDone != nil {
		go func() {
			wg.Wait()
			onDone(!failed.Load())
		}()
	}
}

// PushAgentSettings 向单个节点下发运行时设置（上报/心跳周期，设置页「节点上报」可调）。
// 节点连接建立与设置保存时调用；失败仅记日志，由 watchdog 2 分钟补推循环重试
// （settingsSynced 未置位即补推，成功或重连重发后停止）。
func (h *Hub) PushAgentSettings(serverID uint64) bool {
	payload := protocol.AgentSettingsPayload{
		ReportIntervalSec:    services.AgentReportIntervalSec(h.DB),
		HeartbeatIntervalSec: services.AgentHeartbeatIntervalSec(h.DB),
		MetricsIntervalSec:   services.AgentMetricsIntervalSec(h.DB),
		OnlineIntervalSec:    services.AgentOnlineIntervalSec(h.DB),
	}
	if h.DB != nil && h.DB.Migrator().HasTable(&models.Server{}) {
		var srv models.Server
		if err := h.DB.Select("nic_interfaces").First(&srv, serverID).Error; err == nil {
			ifaces := services.ParseNICInterfaces(srv.NICInterfaces)
			if ifaces == nil {
				ifaces = []string{} // 空非 nil 切片 = 通知 agent 切回自动识别
			}
			payload.NICInterfaces = &ifaces
		}
	}
	res, err := h.Ask(serverID, protocol.MsgAgentSettings, payload, AskTimeout)
	if err != nil {
		log.Printf("nodegate: 下发运行时设置失败 (server=%d): %v", serverID, err)
		return false
	}
	if res != nil && !res.OK {
		log.Printf("nodegate: 节点 %d 拒绝运行时设置: %s", serverID, res.Error)
		return false
	}
	// 成功下发：标记当前连接已同步（连接重建时新 Conn 零值自动回到未同步）
	h.mu.RLock()
	if c, ok := h.conns[serverID]; ok {
		c.settingsSynced.Store(true)
	}
	h.mu.RUnlock()
	return true
}

// BroadcastAgentSettings 向所有在线节点下发运行时设置（设置保存后调用，非阻塞）。
func (h *Hub) BroadcastAgentSettings() {
	h.mu.RLock()
	var serverIDs []uint64
	for id := range h.conns {
		serverIDs = append(serverIDs, id)
	}
	h.mu.RUnlock()
	for _, id := range serverIDs {
		go h.PushAgentSettings(id)
	}
}

func (h *Hub) watchdog() {
	defer h.wg.Done()
	ticker := time.NewTicker(15 * time.Second)
	retryTicker := time.NewTicker(2 * time.Minute) // 待推送配置短周期补推（2026-08-31）
	alignTicker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	defer retryTicker.Stop()
	defer alignTicker.Stop()
	for {
		select {
		case <-h.quit:
			return
		case <-retryTicker.C:
			// 在线节点的待推送配置每 2 分钟补推一次：推送失败（Ask 出错/节点拒绝）不再依赖
			// 1 小时校准兜底。推的是已保存的 config_json（不重新 Generate），绕开 Generate
			// 失败导致的重推死锁；离线节点由上线时 ServeWS 自动补推覆盖，故只遍历注册表。
			h.mu.RLock()
			online := make([]*Conn, 0, len(h.conns))
			for _, c := range h.conns {
				online = append(online, c)
			}
			h.mu.RUnlock()
			for _, c := range online {
				go h.PushPending(c.ServerID)
				// 运行时设置建连下发失败的节点同样补推，直至节点确认（settingsSynced 置位）
				if !c.settingsSynced.Load() {
					go h.PushAgentSettings(c.ServerID)
				}
				// 用户名单与账期映射下发失败的节点每 2 分钟自动重试，直至节点确认（usersSynced 置位）
				if !c.usersSynced.Load() {
					go func(conn *Conn) {
						if err := h.SyncUsers(conn.ServerID); err != nil {
							log.Printf("nodegate: 补推用户名单与账期失败 (server=%d): %v", conn.ServerID, err)
						}
					}(c)
				}
			}
		case <-ticker.C:
			h.pruneEnforced()
			h.maybeFlushNIC(time.Now())
			h.mu.RLock()
			var stale []*Conn
			for _, c := range h.conns {
				if time.Since(time.Unix(c.LastSeen.Load(), 0)) > HeartbeatTimeout {
					stale = append(stale, c)
				}
			}
			h.mu.RUnlock()
			for _, c := range stale {
				log.Printf("nodegate: 节点 %s 心跳超时，断开", c.NodeID)
				c.closeSafe()
			}
		case <-alignTicker.C:
			// 定期 1 小时状态校准：按内容对账，只推真正有变化的节点。
			// 旧实现无条件 SavePending + PushPending，等于每个在线节点每小时无条件断一次
			// （节点侧 RestartWithConfig 没有内容短路，实测同一份内容连推两次会完整走一遍
			// Stop+Start）。Generate 是确定的（无时间/随机源，json.MarshalIndent 对 map 键
			// 排序），所以"内容一字未变"可以直接用逐字节比较判定。
			h.mu.RLock()
			var serverIDs []uint64
			for id := range h.conns {
				serverIDs = append(serverIDs, id)
			}
			h.mu.RUnlock()
			for _, id := range serverIDs {
				go func(sid uint64) {
					if h.Config == nil {
						return
					}
					cfgStr, err := h.Config.Generate(sid)
					if err != nil {
						log.Printf("nodegate: 定期校准生成配置失败 (server=%d): %v", sid, err)
						return
					}
					applied := h.Config.AppliedConfig(sid)
					if p, perr := h.Config.GetPending(sid); perr == nil && p != nil &&
						p.Status == "pushed" && applied == cfgStr {
						// 检查节点磁盘是否偏离：若节点上报了磁盘哈希且与期望哈希不符，冷推整份配置修复
						// （热更在结构对不上时必然失败，见 repairDisk 注释）
						var srv models.Server
						if herr := h.DB.Select("xray_disk_hash").First(&srv, sid).Error; herr == nil &&
							srv.XrayDiskHash != "" && p.AppliedHash != "" && srv.XrayDiskHash != p.AppliedHash {
							log.Printf("nodegate: 定期校准发现节点 %d 磁盘配置偏离，冷推整份配置修复", sid)
							h.repairDisk(sid)
						}
						return // 已生效内容与现场重算相同且磁盘未偏离：无事可做，不打扰节点
					}
					log.Printf("nodegate: 执行定期全量状态校准 (server=%d)", sid)
					if serr := h.Config.SavePending(sid, cfgStr); serr != nil {
						log.Printf("nodegate: 定期校准保存配置失败 (server=%d): %v", sid, serr)
						return
					}
					h.PushPending(sid)
				}(id)
			}
		}
	}
}
