package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/master/nodegate"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/master/xray"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// agentTagPattern 严格限制版本号格式，防恶意路径穿越。
var agentTagPattern = regexp.MustCompile(`^v?\d+(\.\d+)+(-[0-9A-Za-z.-]+)?$`)

// serverView 服务器对外结构。
type serverView struct {
	ID         uint64 `json:"id"`
	Name       string `json:"name"`
	Host         string `json:"host"`
	NodeID       string `json:"node_id"`
	Location     string `json:"location"`
	Remark       string `json:"remark"`
	ExpireAt   string `json:"expire_at"` // 纯日历日 YYYY-MM-DD，空串=未设置
	Price      string `json:"price"`
	IDCAddress string `json:"idc_address"`
	// 网卡周期流量独立配置（2026-12-23 schema v11 解耦，精确到分钟，1000 进制 GB）。
	NICResetMode      string             `json:"nic_reset_mode"`
	NICResetAnchor    string             `json:"nic_reset_anchor"`
	NICResetDays      int                `json:"nic_reset_days"`
	NICInterfaces     []string           `json:"nic_interfaces"`
	DetectedNICs      []protocol.NICInfo `json:"detected_nics,omitempty"`
	NICQuotaGB        int64              `json:"nic_quota_gb"`
	NICQuotaDirection string             `json:"nic_quota_direction"`
	NICTraffic        *nicTrafficView    `json:"nic_traffic,omitempty"`
	Status                int             `json:"status"`                  // 0 离线 1 在线
	SortOrder             int             `json:"sort_order"`              // 排序序号
	ShowInAvailability    bool            `json:"show_in_availability"`    // 是否在用户端「节点可用性」栏目展示
	PublicName            string          `json:"public_name"`             // 用户端可用性栏目对外展示名（留空回退为地区+服务器名）
	ConfigStatus          string          `json:"config_status"`           // pushed / pending / ""（无待推送配置）
	PushError             string          `json:"push_error,omitempty"`    // 待推送配置最近一次失败原因（仅 pending 时有值）
	PushAttempts          int             `json:"push_attempts,omitempty"` // 待推送配置累计失败次数
	PushLastTryAt         *time.Time      `json:"push_last_try_at,omitempty"`
	DefaultOutboundTag    string          `json:"default_outbound_tag"`    // 路由默认出口
	RoutingDomainStrategy string          `json:"routing_domain_strategy"` // 路由域名策略（路由匹配阶段）
	AgentVersion          string          `json:"agent_version"`           // 节点心跳上报的 agent 版本（旧 agent 为空）
	XrayVersion           string          `json:"xray_version,omitempty"`  // 节点心跳上报的 xray 内核版本（旧 agent 为空）
	// 连接数快照（-1 = 从未上报，前端展示为「—」；0 是合法值）
	ConnTCPEstablished int        `json:"conn_tcp_established"`
	ConnTCPTotal       int        `json:"conn_tcp_total"`
	ConnUDP            int        `json:"conn_udp"`
	XrayRunning        bool       `json:"xray_running"`              // 节点心跳上报的 xray 进程运行状态
	XrayState          string     `json:"xray_state,omitempty"`      // running / restarting / failed / stopped（旧 agent 为空）
	XrayLastError      string     `json:"xray_last_error,omitempty"` // 最近一次启动失败原因（含退出码与 xray 原始报错）
	XrayErrorAt        *time.Time `json:"xray_error_at,omitempty"`   // 该原因的观测时刻
	XrayFailures       int        `json:"xray_failures,omitempty"`   // 连续启动失败次数（成功后归零）
	// 配置对账（2026-09-21）：节点上报的两个内容哈希 + 后端推导的面板状态。
	// XrayDiskHash = 节点磁盘配置的 sha256；XrayRunningHash = 节点当前跑着的那份配置的 sha256
	// （xray 只在启动时读一次配置，热更落盘只改磁盘、不改它）。两者不等是热更落盘后的正常
	// 状态，不报警；报警的是 DiskHash 与主控记录的 AppliedHash 对不上（磁盘偏离）。
	XrayDiskHash    string `json:"xray_disk_hash,omitempty"`
	XrayRunningHash string `json:"xray_running_hash,omitempty"`
	ConfigDrift     bool   `json:"config_drift,omitempty"` // 节点磁盘与主控记录不一致
	// PushState 面板状态（四态 + 磁盘偏离），由后端推导，前端不靠字符串猜：
	// none 未投递 / pending 待推送 / rejected 节点拒绝（附原因）/ synced 已同步 / drift 磁盘偏离
	PushState  string     `json:"push_state"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

func toServerView(s *models.Server) serverView {
	return serverView{
		ID: s.ID, Name: s.Name, Host: s.Host, NodeID: s.NodeID,
		Location: s.Location, Remark: s.Remark,
		ExpireAt: s.ExpireAt, Price: s.Price, IDCAddress: s.IDCAddress,
		NICResetMode:      services.NormalizeNICResetMode(s.NICResetMode),
		NICResetAnchor:    s.NICResetAnchor,
		NICResetDays:      s.NICResetDays,
		NICInterfaces:     nonNilStrings(services.ParseNICInterfaces(s.NICInterfaces)),
		NICQuotaGB:        s.NICQuotaGB,
		NICQuotaDirection: services.NICQuotaDirection(s.NICQuotaDirection),
		Status:                s.Status,
		SortOrder:             s.SortOrder,
		ShowInAvailability:    s.ShowInAvailability,
		PublicName:            s.PublicName,
		DefaultOutboundTag:    s.DefaultOutboundTag,
		RoutingDomainStrategy: s.RoutingDomainStrategy,
		AgentVersion:          s.AgentVersion,
		XrayVersion:           s.XrayVersion,
		ConnTCPEstablished:    s.ConnTCPEstablished,
		ConnTCPTotal:          s.ConnTCPTotal,
		ConnUDP:               s.ConnUDP,
		XrayRunning:           s.XrayRunning,
		XrayState:             s.XrayState,
		XrayLastError:         s.XrayLastError,
		XrayErrorAt:           s.XrayErrorAt,
		XrayFailures:          s.XrayFailures,
		XrayDiskHash:          s.XrayDiskHash,
		XrayRunningHash:       s.XrayRunningHash,
		LastSeenAt:            s.LastSeenAt, CreatedAt: s.CreatedAt,
	}
}

// AdminServers GET /api/v1/admin/servers —— 服务器列表（在线状态以网关实时为准，附带配置同步状态）。
func (d *Deps) AdminServers(c *gin.Context) {
	var list []models.Server
	if err := d.DB.Order("sort_order ASC, id ASC").Find(&list).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	// 一次查询所有待推送配置状态（含最近一次失败原因与已应用内容哈希，面板直接展示）
	type pendRow struct {
		ServerID      uint64
		Status        string
		LastError     string
		Attempts      int
		LastAttemptAt *time.Time
		AppliedHash   string
	}
	statusMap := map[uint64]pendRow{}
	var pends []pendRow
	if err := d.DB.Model(&models.PendingConfig{}).
		Select("server_id", "status", "last_error", "attempts", "last_attempt_at", "applied_hash").
		Find(&pends).Error; err == nil {
		for _, p := range pends {
			statusMap[p.ServerID] = p
		}
	}
	items := make([]serverView, 0, len(list))
	for i := range list {
		v := toServerView(&list[i])
		// 在线状态以网关注册表为唯一事实来源双向覆盖：DB status 仅作 Hub 为空时的兜底。
		// 只升不降的话，master 崩溃重启（unregister 未执行）后残留的 status=1 会让节点"永远在线"。
		if d.Hub != nil {
			v.Status = 0
			if d.Hub.IsOnline(v.ID) {
				v.Status = 1
			}
			if snap, ok := d.Hub.GetLatestMetrics(v.ID); ok && snap != nil && len(snap.NICs) > 0 {
				v.DetectedNICs = snap.NICs
			}
		}
		pend, hasPend := statusMap[list[i].ID]
		if hasPend {
			v.ConfigStatus = pend.Status
			if pend.Status == "pending" {
				v.PushError = pend.LastError
				v.PushAttempts = pend.Attempts
				v.PushLastTryAt = pend.LastAttemptAt
			}
			// 磁盘偏离：节点上报的磁盘内容哈希 ≠ 主控记录的「节点磁盘应有的内容」哈希
			// （第三方改过节点配置 / 热更落盘静默失败 / 节点回退过配置）。两边都有值才判定，
			// 避免旧 agent（不上报哈希）或迁移前数据（无 applied_hash）误报。
			if v.XrayDiskHash != "" && pend.AppliedHash != "" && v.XrayDiskHash != pend.AppliedHash {
				v.ConfigDrift = true
			}
		}
		// 面板状态由后端推导（前端不靠字符串猜）：四态 + 磁盘偏离
		v.PushState = pushStateOf(v.ConfigDrift, hasPend, v.ConfigStatus, v.PushError, v.Status)
		items = append(items, v)
	}
	// 网卡周期流量与额度：一次列表请求内按服务器逐个聚合日表（见 servers_nic_traffic.go）。
	d.fillNICTraffic(items, list)
	util.OK(c, gin.H{"items": items})
}

// pushStateOf 推导面板的推送状态（五态）：drift > none > synced > rejected > pending。
// 抽成独立函数供单元测试直接覆盖——面板状态是运维判断"配置到底生效没有"的唯一依据，
// 之前内联在 AdminServers 里只能靠复制一份逻辑来测，等于没测。
func pushStateOf(configDrift bool, hasPend bool, configStatus, pushError string, serverStatus int) string {
	switch {
	case configDrift:
		return "drift"
	case !hasPend:
		return "none"
	case configStatus == "pushed":
		return "synced"
	case pushError != "" && serverStatus == 1:
		// 节点在线却推失败 = 节点拒绝（附原因）；离线导致的重推不算拒绝
		return "rejected"
	default:
		return "pending"
	}
}

// parseExpireDate 归一 VPS 到期时间为业务时区 YYYY-MM-DD HH:MM（精确到分钟；兼容历史纯日期 YYYY-MM-DD）。
//
// 返回空串表示未设置；接受 YYYY-MM-DD HH:mm(:ss)?、RFC3339/T 分隔及纯日期 YYYY-MM-DD（含未补零写法与 / 分隔），
// 非法日期或时间（如 2 月 30 日、25:00）报错。
func parseExpireDate(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", err
	}
	return parseExpireDateTime(s)
}

// parseExpireDateTime 归一到期时间：带时刻时保留到分钟（YYYY-MM-DD HH:mm），纯日期保留 YYYY-MM-DD。
func parseExpireDateTime(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	s = strings.ReplaceAll(s, "/", "-")
	if strings.ContainsAny(s, "T ") {
		sNorm := strings.ReplaceAll(s, "T", " ")
		if strings.HasSuffix(sNorm, "Z") || strings.HasSuffix(sNorm, "z") {
			sNorm = strings.TrimSuffix(strings.TrimSuffix(sNorm, "Z"), "z")
		}
		for _, layout := range []string{
			"2006-01-02 15:04:05",
			"2006-01-02 15:04",
			"2006-1-2 15:04:05",
			"2006-1-2 15:04",
		} {
			if t, err := time.Parse(layout, sNorm); err == nil {
				return t.Format("2006-01-02 15:04"), nil
			}
		}
		if t, err := time.Parse(time.RFC3339, strings.ReplaceAll(s, " ", "T")); err == nil {
			return t.Format("2006-01-02 15:04"), nil
		}
		return "", fmt.Errorf("无法解析到期时间: %s", s)
	}
	return parseCalendarDay(s)
}

// parseCalendarDay 归一纯日历日字符串（YYYY-MM-DD，容忍未补零与 / 分隔；空串=未设置）。
// 与 parseExpireDate 共用同一套写法，网卡统计周期起点也走它。
func parseCalendarDay(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if i := strings.IndexAny(s, "T "); i > 0 { // 完整时间戳：取日期部分
		s = s[:i]
	}
	s = strings.ReplaceAll(s, "/", "-")
	for _, layout := range []string{"2006-01-02", "2006-1-2"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02"), nil
		}
	}
	return "", fmt.Errorf("无法解析日期: %s", s)
}

func (d *Deps) AdminCreateServer(c *gin.Context) {
	var req struct {
		Name                  string          `json:"name" binding:"required,max=64"`
		Host                  string          `json:"host" binding:"required,max=255"`
		Location              string          `json:"location" binding:"max=64"`
		Remark                string          `json:"remark" binding:"max=255"`
		ExpireAt              json.RawMessage `json:"expire_at"`
		Price                 string          `json:"price" binding:"max=64"`
		IDCAddress            string          `json:"idc_address" binding:"max=255"`
		NICResetMode          string          `json:"nic_reset_mode" binding:"max=20"`
		NICResetAnchor        string          `json:"nic_reset_anchor" binding:"max=20"`
		NICResetDays          int             `json:"nic_reset_days" binding:"min=0,max=3650"`
		NICInterfaces         []string        `json:"nic_interfaces"`
		NICQuotaGB            int64           `json:"nic_quota_gb" binding:"min=0,max=10000000"`
		NICQuotaDirection     string          `json:"nic_quota_direction" binding:"max=8"`
		DefaultOutboundTag    string          `json:"default_outbound_tag"`
		RoutingDomainStrategy string          `json:"routing_domain_strategy"`
		SortOrder             *int            `json:"sort_order"`
		ShowInAvailability    bool            `json:"show_in_availability"`
		PublicName            string          `json:"public_name" binding:"max=64"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	expireDate, err := parseExpireDate(req.ExpireAt)
	if err != nil {
		util.BadRequest(c, "到期时间格式错误（需 YYYY-MM-DD 或 YYYY-MM-DD HH:mm）")
		return
	}
	loc := services.BusinessLocation(d.DB)
	resetMode, resetAnchor, resetDays, err := services.ValidateAndNormalizeNICReset(
		req.NICResetMode, req.NICResetAnchor, req.NICResetDays, loc,
	)
	if err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	nicIfaces := services.FormatNICInterfaces(req.NICInterfaces)
	if len(nicIfaces) > 255 {
		util.BadRequest(c, "统计网卡列表过长")
		return
	}
	idcAddr := strings.TrimSpace(req.IDCAddress)
	if req.DefaultOutboundTag == "" {
		req.DefaultOutboundTag = "direct"
	}
	// 未显式指定排序时追加到末尾：启动时已把存量排序值压成 0..N-1，MAX+1 即 N。
	sortOrder := 0
	if req.SortOrder != nil {
		sortOrder = *req.SortOrder
	} else {
		sortOrder = nextSortOrder(d.DB, &models.Server{}, nil)
	}
	nodeID := "node-" + util.RandomID(6)
	secret, err := util.NewNodeSecret()
	if err != nil {
		util.ServerError(c, "生成密钥失败")
		return
	}
	server := models.Server{
		Name:                  req.Name,
		Host:                  req.Host,
		NodeID:                nodeID,
		Secret:                util.HashSecret(secret),
		Location:              req.Location,
		Remark:                req.Remark,
		ExpireAt:              expireDate,
		Price:                 strings.TrimSpace(req.Price),
		IDCAddress:            idcAddr,
		NICResetMode:          resetMode,
		NICResetAnchor:        resetAnchor,
		NICResetDays:          resetDays,
		NICInterfaces:         nicIfaces,
		NICQuotaGB:            req.NICQuotaGB,
		NICQuotaDirection:     services.NICQuotaDirection(req.NICQuotaDirection),
		Status:                0,
		SortOrder:             sortOrder,
		ShowInAvailability:    req.ShowInAvailability,
		PublicName:            strings.TrimSpace(req.PublicName),
		DefaultOutboundTag:    req.DefaultOutboundTag,
		RoutingDomainStrategy: req.RoutingDomainStrategy,
	}
	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&server).Error
	}); err != nil {
		util.ServerError(c, "创建失败")
		return
	}
	if d.Hub != nil {
		d.Hub.ReloadNICConfig(server.ID)
	}
	EnsureDefaultServerOutbounds(d.DB, server.ID)
	util.OK(c, gin.H{
		"server":      toServerView(&server),
		"node_id":     nodeID,
		"secret":      secret, // 仅此一次返回明文
		"install_cmd": installCmd(d.Cfg.App.PublicURL, d.Cfg.App.WSPublicURL, c.Request.Host, nodeID, secret),
	})
}

// AgentInstallScriptURL 节点一键安装脚本下载地址。2026-08-24 仓库拆分收口：
// 脚本权威源在 XPanel-Node 仓库 GitHub Releases（release.yml 随 tag 发布 deploy/install-agent.sh），
// 面板不再充当脚本下载源，杜绝多源漂移（与 agent 内部 upgrade.DefaultRepo 同仓库）。
const AgentInstallScriptURL = "https://github.com/acdc-awa/XPanel-Node/releases/latest/download/install-agent.sh"

// installCmd 生成节点一键安装命令（脚本从 GitHub Releases 拉取；--master 指向节点
// WebSocket 网关入口——四端口拆分后对外路径固定 /node/ws（Caddy 按该路径分流到 WS 端口），
// 也可用 config.yaml 的 app.ws_public_url（如 wss://ws.example.com/node/ws）整体覆盖为任意路径/独立域名）。
func installCmd(publicURL, wsPublicURL, reqHost, nodeID, secret string) string {
	master := strings.TrimSpace(wsPublicURL)
	if master == "" {
		wsScheme := "ws"
		host := publicURL
		if host == "" {
			host = reqHost
		} else {
			host = strings.TrimRight(host, "/")
			if strings.HasPrefix(host, "https://") {
				wsScheme = "wss"
			}
			host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
		}
		master = fmt.Sprintf("%s://%s/node/ws", wsScheme, host)
	}
	return fmt.Sprintf(
		"bash <(curl -fsSL %s) --master %s --node-id %s --secret %s",
		AgentInstallScriptURL, master, nodeID, secret)
}

// AdminUpdateServer PUT /api/v1/admin/servers/:id —— 编辑服务器信息。
func (d *Deps) AdminUpdateServer(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var srv models.Server
	if err := d.DB.First(&srv, id).Error; err != nil {
		util.Fail(c, 404, "服务器不存在")
		return
	}
	var req struct {
		Name                  *string         `json:"name"`
		Host                  *string         `json:"host"`
		Location              *string         `json:"location"`
		Remark                *string         `json:"remark"`
		ExpireAt              json.RawMessage `json:"expire_at"` // 三元：缺省不更新 / null 或空串清空 / 字符串更新
		Price                 *string         `json:"price"`
		IDCAddress            *string         `json:"idc_address"`
		NICResetMode          *string         `json:"nic_reset_mode"`
		NICResetAnchor        *string         `json:"nic_reset_anchor"`
		NICResetDays          *int            `json:"nic_reset_days"`
		NICInterfaces         *[]string       `json:"nic_interfaces"`
		NICQuotaGB            *int64          `json:"nic_quota_gb"`
		NICQuotaDirection     *string         `json:"nic_quota_direction"`
		DefaultOutboundTag    *string         `json:"default_outbound_tag"`
		RoutingDomainStrategy *string         `json:"routing_domain_strategy"`
		SortOrder             *int            `json:"sort_order"`
		ShowInAvailability    *bool           `json:"show_in_availability"`
		PublicName            *string         `json:"public_name"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	updates := map[string]any{}
	hostChanged := false
	nicResetChanged := false
	nicInterfacesChanged := false
	if req.Name != nil {
		if *req.Name == "" {
			util.BadRequest(c, "名称不能为空")
			return
		}
		updates["name"] = *req.Name
	}
	if req.Host != nil {
		if *req.Host == "" {
			util.BadRequest(c, "服务器地址不能为空")
			return
		}
		if *req.Host != srv.Host {
			hostChanged = true
		}
		updates["host"] = *req.Host
	}
	if req.Location != nil {
		updates["location"] = *req.Location
	}
	if req.Remark != nil {
		updates["remark"] = *req.Remark
	}
	if req.SortOrder != nil {
		updates["sort_order"] = *req.SortOrder
	}
	if req.ShowInAvailability != nil {
		updates["show_in_availability"] = *req.ShowInAvailability
	}
	if req.PublicName != nil {
		pn := strings.TrimSpace(*req.PublicName)
		if len([]rune(pn)) > 64 {
			util.BadRequest(c, "对外展示名不能超过 64 个字符")
			return
		}
		updates["public_name"] = pn
	}
	if req.ExpireAt != nil && len(req.ExpireAt) > 0 {
		// null / 空串都归一为 ""（清空），非空则为 YYYY-MM-DD
		exp, err := parseExpireDate(req.ExpireAt)
		if err != nil {
			util.BadRequest(c, "到期时间格式错误（需 YYYY-MM-DD 或 YYYY-MM-DD HH:mm）")
			return
		}
		updates["expire_at"] = exp
	}
	if req.Price != nil {
		updates["price"] = strings.TrimSpace(*req.Price)
	}
	if req.IDCAddress != nil {
		updates["idc_address"] = strings.TrimSpace(*req.IDCAddress)
	}
	// 网卡周期流量独立配置（schema v11）：重置模式 / 锚点时刻(HH:MM) / 滚动天数 / 统计网卡 / 额度 / 口径。
	if req.NICResetMode != nil || req.NICResetAnchor != nil || req.NICResetDays != nil {
		effMode := srv.NICResetMode
		if req.NICResetMode != nil {
			effMode = *req.NICResetMode
		}
		effAnchor := srv.NICResetAnchor
		if req.NICResetAnchor != nil {
			effAnchor = *req.NICResetAnchor
		}
		effDays := srv.NICResetDays
		if req.NICResetDays != nil {
			effDays = *req.NICResetDays
		}
		loc := services.BusinessLocation(d.DB)
		normMode, normAnchor, normDays, err := services.ValidateAndNormalizeNICReset(effMode, effAnchor, effDays, loc)
		if err != nil {
			util.BadRequest(c, err.Error())
			return
		}
		updates["nic_reset_mode"] = normMode
		updates["nic_reset_anchor"] = normAnchor
		updates["nic_reset_days"] = normDays
		nicResetChanged = true
	}
	if req.NICInterfaces != nil {
		formatted := services.FormatNICInterfaces(*req.NICInterfaces)
		if len(formatted) > 255 {
			util.BadRequest(c, "统计网卡列表过长")
			return
		}
		if formatted != srv.NICInterfaces {
			nicInterfacesChanged = true
		}
		updates["nic_interfaces"] = formatted
	}
	if req.NICQuotaGB != nil {
		if *req.NICQuotaGB < 0 || *req.NICQuotaGB > 10000000 {
			util.BadRequest(c, "流量额度需在 0-10000000 GB 之间")
			return
		}
		updates["nic_quota_gb"] = *req.NICQuotaGB
	}
	if req.NICQuotaDirection != nil {
		newDir := services.NICQuotaDirection(*req.NICQuotaDirection)
		updates["nic_quota_direction"] = newDir
		// 额度口径变更时（如 total → rx），旧按原口径分摊的校准偏移不再匹配，自动清除避免展示失真。
		if newDir != services.NICQuotaDirection(srv.NICQuotaDirection) && srv.NICCalCycleStart != "" {
			updates["nic_cal_cycle_start"] = ""
			updates["nic_cal_rx_offset"] = int64(0)
			updates["nic_cal_tx_offset"] = int64(0)
		}
	}
	// 这两项只在本机配置生成期读取（outbounds[0] 兜底出口 / routing.domainStrategy），
	// 写库不会自动下发，必须显式重推本机。
	ownConfigChanged := false
	if req.DefaultOutboundTag != nil {
		if *req.DefaultOutboundTag != srv.DefaultOutboundTag {
			ownConfigChanged = true
		}
		updates["default_outbound_tag"] = *req.DefaultOutboundTag
	}
	if req.RoutingDomainStrategy != nil {
		if *req.RoutingDomainStrategy != srv.RoutingDomainStrategy {
			ownConfigChanged = true
		}
		updates["routing_domain_strategy"] = *req.RoutingDomainStrategy
	}
	if len(updates) > 0 {
		if err := d.DB.Model(&srv).Updates(updates).Error; err != nil {
			util.ServerError(c, "更新失败")
			return
		}
	}
	if d.Hub != nil {
		if nicResetChanged {
			d.Hub.ReloadNICConfig(id)
		}
		if nicInterfacesChanged {
			go func(sid uint64) {
				if d.Hub.PushAgentSettings(sid) {
					d.Hub.RefreshNICs(sid)
				}
			}(id)
		}
	}
	if ownConfigChanged {
		if err := d.enqueueConfig(id); err != nil {
			pushFail(c, id, err)
			return
		}
	}
	// 服务器地址变化 → 引用本机入站的链式出站、指向本机入站的四层直通，端点（vnext address /
	// redirect 目标）都是生成期现场读 server.host 派生的，引用方库里不会跟着变，必须重推。
	// 不过滤本机：直通落地若在本机，它的 redirect 也内嵌了本机新地址（上面已推过本机时跳过）。
	if hostChanged {
		var inboundIDs []uint64
		if err := d.DB.Model(&models.Inbound{}).Where("server_id = ?", id).
			Pluck("id", &inboundIDs).Error; err == nil {
			exclude := uint64(0)
			if ownConfigChanged {
				exclude = id // 本机已在上一段推过，避免一次编辑触发两次 xray 重启
			}
			d.enqueueDependentServers(inboundIDs, exclude)
		}
	}
	d.DB.First(&srv, id)
	util.OK(c, gin.H{"server": toServerView(&srv)})
}

// AdminResetSecret POST /api/v1/admin/servers/:id/reset-secret —— 重置节点密钥（旧密钥立即失效，返回新 secret 一次）。
func (d *Deps) AdminResetSecret(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var srv models.Server
	if err := d.DB.First(&srv, id).Error; err != nil {
		util.Fail(c, 404, "服务器不存在")
		return
	}
	secret, err := util.NewNodeSecret()
	if err != nil {
		util.ServerError(c, "生成密钥失败")
		return
	}
	if err := d.DB.Model(&srv).Update("secret", util.HashSecret(secret)).Error; err != nil {
		util.ServerError(c, "重置失败")
		return
	}
	// 旧密钥已被替换，主动断开当前在网长连接促使其重新使用新密钥握手（若使用旧密钥则握手失败）
	if d.Hub != nil {
		d.Hub.Disconnect(id)
	}
	util.OK(c, gin.H{
		"node_id":     srv.NodeID,
		"secret":      secret, // 仅此一次返回明文
		"install_cmd": installCmd(d.Cfg.App.PublicURL, d.Cfg.App.WSPublicURL, c.Request.Host, srv.NodeID, secret),
	})
}

// AdminDeleteServer DELETE /api/v1/admin/servers/:id —— 归档服务器并级联清理入站/授权/待推送配置/节点上报。
//
// 2026-10-25 起 servers 行改为软删除（保留名称与 ID），其余关联数据仍硬删除：
//   - 服务器从列表/拓扑/接入点候选/节点认证中消失，已下线的 Agent 无法再连接；
//   - 历史 traffic_logs 靠 server_id 继续归集到该服务器，仪表盘标注「已删除」；
//   - 保留行可避免 SQLite 复用旧主键，导致新服务器继承旧服务器的历史流量。
func (d *Deps) AdminDeleteServer(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	// U4：检查其他服务器出站是否引用本服务器入站（落地链路）——删除会使引用方配置生成死锁
	var refCnt int64
	d.DB.Model(&models.ServerOutbound{}).
		Joins("JOIN inbounds ON inbounds.id = server_outbounds.inbound_ref").
		Where("inbounds.server_id = ?", id).Count(&refCnt)
	if refCnt > 0 {
		util.BadRequest(c, "该服务器有 "+strconv.FormatInt(refCnt, 10)+" 个出站引用其入站（落地），无法删除，请先解除引用")
		return
	}

	// 接入点引用保护（AP 单点授权：删除会使订阅管道断裂）
	var inboundIDs []uint64
	d.DB.Model(&models.Inbound{}).Where("server_id = ?", id).Pluck("id", &inboundIDs)
	if len(inboundIDs) > 0 {
		var apDirect int64
		d.DB.Model(&models.UserAccessPoint{}).Where("target_inbound_id IN ?", inboundIDs).Count(&apDirect)
		if apDirect > 0 {
			util.BadRequest(c, "该服务器入站被 "+strconv.FormatInt(apDirect, 10)+" 个用户接入点直连引用，无法删除，请先解除接入点连线")
			return
		}
		// 四层直通管道引用保护：检查其他服务器上的直通管道是否引用本服务器的入站为落地
		var tunnelRefCnt int64
		d.DB.Model(&models.Inbound{}).
			Where("(type = ? OR protocol = ?) AND target_inbound_id IN ? AND server_id != ?", models.InboundTypeTunnel, models.ProtocolTunnel, inboundIDs, id).
			Count(&tunnelRefCnt)
		if tunnelRefCnt > 0 {
			util.BadRequest(c, "该服务器入站被 "+strconv.FormatInt(tunnelRefCnt, 10)+" 个其他服务器的四层直通管道引用为落地目标，无法删除，请先解除直通连线")
			return
		}
	}

	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		if len(inboundIDs) > 0 {
			if err := tx.Where("server_id = ?", id).Delete(&models.Inbound{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("server_id = ?", id).Delete(&models.ServerOutbound{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&models.ServerRoutingRule{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&models.PendingConfig{}).Error; err != nil {
			return err
		}
		// P2-6：删除服务器时同步清理待推证书，避免悬挂 PendingCert。
		if err := tx.Where("server_id = ?", id).Delete(&models.PendingCert{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&models.NodeReport{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&models.ServerNICTraffic{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Server{}, id).Error
	}); err != nil {
		util.ServerError(c, "删除失败")
		return
	}
	// 服务器已从数据库删除：先断开长连接（readPump 停止后不再有新帧进累计器），
	// 再清掉内存累计器，避免删除后又被一帧迟到指标写回日表。
	if d.Hub != nil {
		d.Hub.Disconnect(id)
		d.Hub.ForgetNIC(id)
	}
	util.OK(c, gin.H{"deleted": id})
}

// ---- 统一服务器指令入口 ----
//
// POST /api/v1/admin/servers/command
// body: {"ids":[1,2,3],"type":"...","target":"vX","force":false,"config_json":"...","lines":100}
//
// 动作类（upgrade_agent / upgrade_xray / restart_xray）支持 1..100 台：逐台预检后立即返回
// dispatched/skipped，实际下发走 goroutine（升级要等节点拉完二进制，最长 5 分钟），
// 进度统一经 GET /servers/upgrade-status?ids= 轮询（kind 区分 agent / xray / restart）。
// 查询与推送类（get_status / get_logs / push_config）只接受单台，同步返回节点回执。

// commandItem 已通过预检、等待下发的服务器。
type commandItem struct {
	ID    uint64 `json:"id"`
	Name  string `json:"name"`
	Force bool   `json:"-"` // 逐台判定的强制位（降级/重装），不对外暴露
}

// commandSkip 被预检跳过的服务器与原因。
type commandSkip struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

func dedupeIDs(ids []uint64) []uint64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[uint64]bool, len(ids))
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// isActionCommand 是否是「下发即返回、进度靠轮询」的动作类指令。
func isActionCommand(msgType string) bool {
	switch msgType {
	case protocol.MsgUpgradeAgent, protocol.MsgUpgradeXray, protocol.MsgRestartXray:
		return true
	}
	return false
}

// upgradeKind 进度对象标识：agent（默认）| xray | restart。restart 只由主控写入，
// agent 侧永远不发；旧主控忽略该字段，故不构成协议变更。
func upgradeKind(msgType string) string {
	switch msgType {
	case protocol.MsgUpgradeXray:
		return "xray"
	case protocol.MsgRestartXray:
		return "restart"
	}
	return "agent"
}

func actionLabel(msgType string, force bool) string {
	switch msgType {
	case protocol.MsgUpgradeXray:
		if force {
			return "Xray 内核重装/降级"
		}
		return "Xray 内核升级"
	case protocol.MsgRestartXray:
		return "重启"
	}
	if force {
		return "Agent 回滚/重装"
	}
	return "Agent 自升级"
}

func (d *Deps) AdminServerCommand(c *gin.Context) {
	var req struct {
		IDs        []uint64 `json:"ids" binding:"required,min=1,max=100"`
		Type       string   `json:"type" binding:"required"`
		ConfigJSON string   `json:"config_json"`
		Lines      int      `json:"lines"`
		Target     string   `json:"target"`
		Force      bool     `json:"force"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	ids := dedupeIDs(req.IDs)
	if len(ids) == 0 {
		util.BadRequest(c, "请至少选择一台服务器")
		return
	}
	if isActionCommand(req.Type) {
		if d.Hub == nil {
			util.ServerError(c, "节点网关未初始化")
			return
		}
		target, dispatched, skipped, err := d.dispatchAction(c.Request.Context(), ids, req.Type, req.Target, req.Force)
		if err != nil {
			util.Fail(c, 400, err.Error())
			return
		}
		util.OK(c, gin.H{"target": target, "dispatched": dispatched, "skipped": skipped})
		return
	}
	// 查询/推送类维持单台同步语义：各自的 payload 不同，批量没有意义，
	// 也避免一次请求被最慢的节点拖住。
	if len(ids) != 1 {
		util.BadRequest(c, "该指令一次只能操作一台服务器")
		return
	}
	d.runCommandSync(c, ids[0], req.Type, req.ConfigJSON, req.Lines)
}

// agentUpgradeSkipReason Agent 自升级的预检：返回跳过原因，空串表示可以下发。
//
// 三种情形：
//   - 非 force：目标不高于当前版本 ⇒ 无需升级（"已是最新版本"）；
//   - force 且目标更低/相同：合法的回滚或**重装**——同版本不是无效请求，节点会重新
//     下载并替换二进制（二进制损坏/被替换的修复路径，与内核同版本重装同语义）；
//   - force 但当前 agent 低于 v0.1.17：旧 agent 不认识 force 字段且硬编码拒绝回滚，只能跳过。
func agentUpgradeSkipReason(srv models.Server, target string, force bool) string {
	if srv.AgentVersion == "" {
		return "" // 旧 agent 未上报版本，交给节点自己判断
	}
	if !force {
		if CompareAgentVersion(srv.AgentVersion, target) >= 0 {
			return "已是最新版本 " + srv.AgentVersion
		}
		return ""
	}
	if srv.AgentVersion != "dev" && CompareAgentVersion(srv.AgentVersion, "v0.1.17") < 0 {
		return "当前 Agent " + srv.AgentVersion + " 不支持在线回滚（需 v0.1.17 及以上）"
	}
	return ""
}

// dispatchAction 预检 → 标记排队 → 逐台下发，返回目标版本、派发与被跳过清单。
func (d *Deps) dispatchAction(ctx context.Context, ids []uint64, msgType, rawTarget string, force bool) (string, []commandItem, []commandSkip, error) {
	target := strings.TrimSpace(rawTarget)
	switch msgType {
	case protocol.MsgUpgradeAgent:
		if target != "" && !agentTagPattern.MatchString(target) {
			return "", nil, nil, fmt.Errorf("目标版本号格式不正确（示例：v0.1.15）")
		}
		if target == "" {
			if latest, _, err := d.GetCachedAgentLatestVersion(ctx, false); err == nil {
				target = latest
			}
		}
		if target == "" {
			return "", nil, nil, fmt.Errorf("无法确定目标版本（官方最新版本查询失败，可稍后重试）")
		}
	case protocol.MsgUpgradeXray:
		if target != "" && !agentTagPattern.MatchString(target) {
			return "", nil, nil, fmt.Errorf("Xray 版本号格式不正确（示例：v26.10.21）")
		}
		// 目标留空时尽量替调用方解析到官方最新；解析失败也不阻塞（节点自己会查）。
		if target == "" && !force {
			if versions, _, err := d.GetCachedXrayVersions(ctx, false); err == nil && len(versions) > 0 {
				target = versions[0]
			}
		}
	}

	dispatched := make([]commandItem, 0, len(ids))
	skipped := make([]commandSkip, 0)
	for _, id := range ids {
		var srv models.Server
		if err := d.DB.First(&srv, id).Error; err != nil {
			skipped = append(skipped, commandSkip{ID: id, Reason: "服务器不存在"})
			continue
		}
		if !d.Hub.IsOnline(id) {
			skipped = append(skipped, commandSkip{ID: id, Name: srv.Name, Reason: "服务器离线"})
			continue
		}
		effForce := force
		switch msgType {
		case protocol.MsgUpgradeAgent:
			if reason := agentUpgradeSkipReason(srv, target, force); reason != "" {
				skipped = append(skipped, commandSkip{ID: id, Name: srv.Name, Reason: reason})
				continue
			}
		case protocol.MsgUpgradeXray:
			if srv.XrayVersion != "" && target != "" {
				switch CompareAgentVersion(srv.XrayVersion, target) {
				case 0:
					if !force {
						skipped = append(skipped, commandSkip{ID: id, Name: srv.Name, Reason: "已是目标内核 " + srv.XrayVersion})
						continue
					}
					effForce = true // 同版本重装
				case 1:
					effForce = true // 显式选择更旧的内核 = 有意降级
				}
			}
		}
		d.Hub.SetUpgradeStatus(id, &protocol.UpgradeProgressPayload{
			Phase:   "starting",
			Target:  target,
			Message: "已加入队列，等待下发" + actionLabel(msgType, effForce) + "指令…",
			Kind:    upgradeKind(msgType),
			TS:      time.Now().Unix(),
		})
		dispatched = append(dispatched, commandItem{ID: id, Name: srv.Name, Force: effForce})
	}

	for _, it := range dispatched {
		go d.runAction(it, msgType, target)
	}
	return target, dispatched, skipped, nil
}

// runAction 单台下发与终态落库。升级要等节点从 GitHub 拉完二进制，用专用长超时。
func (d *Deps) runAction(it commandItem, msgType, target string) {
	var payload any
	timeout := nodegate.AskTimeout
	switch msgType {
	case protocol.MsgUpgradeAgent:
		payload = protocol.UpgradeAgentPayload{Target: target, Force: it.Force}
		timeout = nodegate.UpgradeAskTimeout
	case protocol.MsgUpgradeXray:
		payload = protocol.UpgradeXrayPayload{Target: target, Force: it.Force}
		timeout = nodegate.UpgradeAskTimeout
	}
	res, err := d.Hub.Ask(it.ID, msgType, payload, timeout)
	kind := upgradeKind(msgType)
	label := actionLabel(msgType, it.Force)
	if err != nil {
		d.Hub.SetUpgradeStatus(it.ID, &protocol.UpgradeProgressPayload{
			Phase: "failed", Target: target, Message: label + "指令超时或失败", Error: err.Error(), Kind: kind, TS: time.Now().Unix(),
		})
		return
	}
	msg := label + "完成"
	if s, ok := res.Data.(string); ok && s != "" {
		msg = s
	}
	if !res.OK {
		d.Hub.SetUpgradeStatus(it.ID, &protocol.UpgradeProgressPayload{
			Phase: "failed", Target: target, Message: label + "失败", Error: res.Error, Kind: kind, TS: time.Now().Unix(),
		})
		return
	}
	// 回滚请求被节点当成「已是最新/无需操作」时不能报成功（旧 agent 会静默 no-op）。
	if msgType == protocol.MsgUpgradeAgent && it.Force &&
		(strings.Contains(msg, "已是最新版本") || strings.Contains(msg, "无需升级") || strings.Contains(msg, "无需操作")) {
		d.Hub.SetUpgradeStatus(it.ID, &protocol.UpgradeProgressPayload{
			Phase: "failed", Target: target, Message: label + "失败", Error: "服务器未执行回滚操作（" + msg + "）", Kind: kind, TS: time.Now().Unix(),
		})
		return
	}
	d.Hub.SetUpgradeStatus(it.ID, &protocol.UpgradeProgressPayload{
		Phase: "success", Target: target, Message: msg, Kind: kind, TS: time.Now().Unix(),
	})
}

// runCommandSync 单台同步指令（查询/推送），保持原有回执语义。
func (d *Deps) runCommandSync(c *gin.Context, id uint64, msgType, configJSON string, lines int) {
	if d.Hub == nil {
		util.ServerError(c, "节点网关未初始化")
		return
	}
	var payload any
	switch msgType {
	case protocol.MsgPushConfig:
		// 未显式传 config_json 时（管理端服务器详情页「推送配置」），按当前配置生成并经标准冷推链路
		// （CAPusher → CertSyncer → MsgPushConfig → MarkApplied → SyncUsers / CertGC）同步下发；
		// 显式传 config_json 时，同样先同步推齐托管 CA 与服务端证书，拒绝在缺证书时直接冷推。
		if strings.TrimSpace(configJSON) == "" {
			if d.Config == nil {
				util.ServerError(c, "配置服务未初始化")
				return
			}
			var srv models.Server
			if err := d.DB.Select("id").First(&srv, id).Error; err != nil {
				util.Fail(c, 404, "服务器不存在")
				return
			}
			cfg, err := d.Config.Generate(id)
			if err != nil {
				log.Printf("servers: 生成服务器 %d 配置失败: %v", id, err)
				util.BadRequest(c, "生成配置失败")
				return
			}
			if err := d.Config.SavePending(id, cfg); err != nil {
				log.Printf("servers: 保存服务器 %d 待推送配置失败: %v", id, err)
				util.ServerError(c, "保存待推送配置失败")
				return
			}
			d.Hub.PushPending(id)
			p, perr := d.Config.GetPending(id)
			if perr == nil && p != nil && p.Status == "pushed" {
				util.OK(c, gin.H{"ok": true})
				return
			}
			errText := "配置推送失败"
			if p != nil && p.LastError != "" {
				errText = p.LastError
			}
			util.OK(c, gin.H{"ok": false, "error": errText})
			return
		}
		d.PushPendingCAs(id)
		if err := d.EnsureConfigCerts(id, configJSON); err != nil {
			log.Printf("servers: 指令推送配置前下发证书失败 (server=%d): %v", id, err)
			util.OK(c, gin.H{"ok": false, "error": "证书下发失败，暂缓推送配置"})
			return
		}
		payload = protocol.PushConfigPayload{ConfigJSON: configJSON}
	case protocol.MsgGetStatus:
		payload = nil
	case protocol.MsgGetLogs:
		payload = protocol.GetLogsPayload{Lines: lines}
	default:
		util.BadRequest(c, "不支持的指令类型")
		return
	}
	res, err := d.Hub.Ask(id, msgType, payload, nodegate.AskTimeout)
	if err != nil {
		util.Fail(c, 502, "指令失败: "+err.Error())
		return
	}
	if msgType == protocol.MsgGetStatus && res != nil && res.OK {
		d.Hub.CacheStatusData(id, res.Data)
	}
	util.OK(c, gin.H{"ok": res.OK, "error": res.Error, "data": res.Data})
}

// AdminGetServerUpgradeStatus GET /api/v1/admin/servers/:id/upgrade-status
// 查询节点当前的 Agent 升级进度与状态。
func (d *Deps) AdminGetServerUpgradeStatus(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	if d.Hub == nil {
		util.OK(c, gin.H{"status": nil})
		return
	}
	st := d.Hub.GetUpgradeStatus(id)
	util.OK(c, gin.H{"status": st})
}

// AdminGetUpgradeStatuses GET /api/v1/admin/servers/upgrade-status?ids=1,2
// 批量查询升级进度快照（ids 省略 = 全部有记录的节点），供批量升级总览轮询。
func (d *Deps) AdminGetUpgradeStatuses(c *gin.Context) {
	var ids []uint64
	if v := c.Query("ids"); v != "" {
		for _, p := range strings.Split(v, ",") {
			if id, err := strconv.ParseUint(strings.TrimSpace(p), 10, 64); err == nil {
				ids = append(ids, id)
			}
		}
	}
	if d.Hub == nil {
		util.OK(c, gin.H{"statuses": map[uint64]*protocol.UpgradeProgressPayload{}})
		return
	}
	util.OK(c, gin.H{"statuses": d.Hub.GetUpgradeStatuses(ids)})
}

// AdminReorderServers PUT /api/v1/admin/servers/order
// body: {"ids":[...]} —— 全量顺序（数组下标即新 sort_order）。
// 只允许整表重排：ids 必须恰好覆盖当前全部未归档服务器，否则说明页面数据已过期。
func (d *Deps) AdminReorderServers(c *gin.Context) {
	reorderAll(c, d.DB, &models.Server{}, nil, "排序列表已过期（服务器数量已变化），请刷新后重试")
}

// AdminGetServerConfigPreview GET /api/v1/admin/servers/:id/config-preview
// 实时渲染该服务器按当前数据库预期应该推送到节点的完整 Xray 配置（只读预览，无网络副作用）。
func (d *Deps) AdminGetServerConfigPreview(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var srv models.Server
	if err := d.DB.First(&srv, id).Error; err != nil {
		util.Fail(c, 404, "服务器不存在")
		return
	}
	if d.Config == nil {
		util.ServerError(c, "配置服务未初始化")
		return
	}
	cfgStr, err := d.Config.Generate(id)
	if err != nil {
		util.BadRequest(c, "配置生成失败: "+err.Error())
		return
	}
	util.OK(c, gin.H{
		"config": cfgStr,
	})
}

// AdminServerMetrics GET /api/v1/admin/servers/:id/metrics —— 查询节点时序监控数据 (1h/6h/24h/7d/30d)。
// 每档的读桶不小于存储分辨率（见 services.CompactNodeReports 的分级降采样档位），
// 否则桶内无真实采样点、只能靠前向填充造曲线。
// 每档同时给出桶内均值与桶内峰值：均值看趋势，峰值看容量（带宽/CPU 的瞬时尖峰是均值抹掉的）。
func (d *Deps) AdminServerMetrics(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var srv models.Server
	if err := d.DB.First(&srv, id).Error; err != nil {
		util.Fail(c, 404, "服务器不存在")
		return
	}

	timeRange := c.DefaultQuery("range", "1h")
	now := time.Now().UTC()
	var span time.Duration
	var bucketDuration time.Duration
	var timeFmt string

	switch timeRange {
	case "6h":
		span = 6 * time.Hour
		bucketDuration = 3 * time.Minute
		timeFmt = "15:04"
	case "24h":
		span = 24 * time.Hour
		bucketDuration = 10 * time.Minute
		timeFmt = "15:04"
	case "7d":
		// 30m 桶（而非 1h）：降采样档位放宽到 10m 后，桶内仍有 3 个真实采样点，
		// 均值不再是「某一个瞬间的读数」，点数 336 也仍在图表可读范围内。
		span = 7 * 24 * time.Hour
		bucketDuration = 30 * time.Minute
		timeFmt = "01-02 15:00"
	case "30d":
		// 覆盖 node_reports 的完整保留期（默认 30 天）；1h 桶 = 720 点。
		span = 30 * 24 * time.Hour
		bucketDuration = 1 * time.Hour
		timeFmt = "01-02 15:00"
	case "1h":
		fallthrough
	default:
		timeRange = "1h"
		span = 1 * time.Hour
		bucketDuration = 1 * time.Minute
		timeFmt = "15:04"
	}

	// 只画已封口的整桶：窗口右界对齐到 bucketDuration 整格（不含当前未结束的半截桶），
	// 避免刷新时桶边界随秒数漂移或最后一桶因样本不全出现断崖。
	endTime := now.Truncate(bucketDuration)
	startTime := endTime.Add(-span)

	var reports []models.NodeReport
	d.DB.Where("server_id = ? AND reported_at >= ? AND reported_at < ?", id, startTime, endTime).
		Order("reported_at ASC").
		Find(&reports)

	numBuckets := int(endTime.Sub(startTime) / bucketDuration)
	if numBuckets < 1 {
		numBuckets = 1
	}

	type bucketAgg struct {
		timeStr   string
		cpuSum    float64
		memSum    float64
		memTotal  uint64
		diskSum   float64
		diskTotal uint64
		rxRateSum float64
		txRateSum float64
		usersSum  int
		count     int
		// 桶内峰值（原始采样点的最大值）。count==0 时无意义，由首个采样点直接初始化，
		// 不用 0 当哨兵——CPU/速率本就可能为 0，哨兵会让真实 0 值被 max 判成「未初始化」。
		cpuMax    float64
		memMax    float64
		diskMax   float64
		rxRateMax float64
		txRateMax float64
		usersMax  int
		// 连接数（整机 socket 数，瞬时量）：只累加有数据的行（本列上线前的存量行、
		// 旧 agent、非 Linux 节点都是 NULL），connCount 决定桶内有没有可比样本。
		connEstSum   int
		connTotalSum int
		connUDPSum   int
		connCount    int
	}

	buckets := make([]bucketAgg, numBuckets)
	timestampsISO := make([]string, numBuckets)
	for i := 0; i < numBuckets; i++ {
		bTime := startTime.Add(time.Duration(i) * bucketDuration)
		buckets[i].timeStr = bTime.Format(timeFmt)
		// 原始 UTC 时间戳：供前端按「显示时区」渲染坐标轴，避免坐标轴被服务器时区决定。
		timestampsISO[i] = bTime.UTC().Format(time.RFC3339)
	}

	for _, r := range reports {
		idx := int(r.ReportedAt.Sub(startTime) / bucketDuration)
		if idx >= 0 && idx < numBuckets {
			b := &buckets[idx]
			if b.count == 0 {
				b.cpuMax, b.memMax, b.diskMax = r.CPU, r.Mem, r.Disk
				b.rxRateMax, b.txRateMax = r.RxRate, r.TxRate
				b.usersMax = r.OnlineUsers
			} else {
				b.cpuMax = math.Max(b.cpuMax, r.CPU)
				b.memMax = math.Max(b.memMax, r.Mem)
				b.diskMax = math.Max(b.diskMax, r.Disk)
				b.rxRateMax = math.Max(b.rxRateMax, r.RxRate)
				b.txRateMax = math.Max(b.txRateMax, r.TxRate)
				if r.OnlineUsers > b.usersMax {
					b.usersMax = r.OnlineUsers
				}
			}
			b.cpuSum += r.CPU
			b.memSum += r.Mem
			if r.MemTotal > 0 {
				b.memTotal = r.MemTotal
			}
			b.diskSum += r.Disk
			if r.DiskTotal > 0 {
				b.diskTotal = r.DiskTotal
			}
			b.rxRateSum += r.RxRate
			b.txRateSum += r.TxRate
			b.usersSum += r.OnlineUsers
			if r.ConnTCPEstablished != nil && r.ConnTCPTotal != nil && r.ConnUDP != nil {
				b.connEstSum += *r.ConnTCPEstablished
				b.connTotalSum += *r.ConnTCPTotal
				b.connUDPSum += *r.ConnUDP
				b.connCount++
			}
			b.count++
		}
	}

	timestamps := make([]string, numBuckets)
	cpuList := make([]float64, numBuckets)
	memPercentList := make([]float64, numBuckets)
	memUsedList := make([]float64, numBuckets)
	diskPercentList := make([]float64, numBuckets)
	rxMbpsList := make([]float64, numBuckets)
	txMbpsList := make([]float64, numBuckets)
	usersList := make([]int, numBuckets)
	cpuMaxList := make([]float64, numBuckets)
	memPercentMaxList := make([]float64, numBuckets)
	diskPercentMaxList := make([]float64, numBuckets)
	rxMbpsMaxList := make([]float64, numBuckets)
	txMbpsMaxList := make([]float64, numBuckets)
	usersMaxList := make([]int, numBuckets)
	// 连接数用 -1 表示「该桶没有可比样本」——0 是合法值（空闲节点），不能当哨兵。
	connEstList := make([]int, numBuckets)
	connTotalList := make([]int, numBuckets)
	connUDPList := make([]int, numBuckets)
	for i := 0; i < numBuckets; i++ {
		connEstList[i], connTotalList[i], connUDPList[i] = -1, -1, -1
	}

	// 已用字节 / 总量 → 百分比，1 位小数、封顶 100。均值与峰值共用，保证两条线同口径可比。
	pctOf := func(used float64, total uint64) float64 {
		if total == 0 {
			return 0
		}
		pct := used / float64(total) * 100
		if pct > 100 {
			pct = 100
		}
		return float64(int(pct*10)) / 10
	}
	// 字节/秒 -> Mbps (8 / 1,000,000)，2 位小数。
	mbpsOf := func(bytesPerSec float64) float64 {
		return float64(int(bytesPerSec*8/1_000_000*100)) / 100
	}

	var lastMemTotal uint64
	var lastDiskTotal uint64

	for i := 0; i < numBuckets; i++ {
		b := buckets[i]
		timestamps[i] = b.timeStr
		if b.memTotal > 0 {
			lastMemTotal = b.memTotal
		}
		if b.diskTotal > 0 {
			lastDiskTotal = b.diskTotal
		}

		if b.count > 0 {
			cVal := b.cpuSum / float64(b.count)
			mVal := b.memSum / float64(b.count)
			dVal := b.diskSum / float64(b.count)
			cpuList[i] = float64(int(cVal*10)) / 10
			memUsedList[i] = mVal
			memPercentList[i] = pctOf(mVal, lastMemTotal)
			diskPercentList[i] = pctOf(dVal, lastDiskTotal)
			rxMbpsList[i] = mbpsOf(b.rxRateSum / float64(b.count))
			txMbpsList[i] = mbpsOf(b.txRateSum / float64(b.count))
			usersList[i] = b.usersSum / b.count
			// 峰值：桶内原始采样点的最大值，不参与平均。
			cpuMaxList[i] = float64(int(b.cpuMax*10)) / 10
			memPercentMaxList[i] = pctOf(b.memMax, lastMemTotal)
			diskPercentMaxList[i] = pctOf(b.diskMax, lastDiskTotal)
			rxMbpsMaxList[i] = mbpsOf(b.rxRateMax)
			txMbpsMaxList[i] = mbpsOf(b.txRateMax)
			usersMaxList[i] = b.usersMax
			// 连接数：桶内采样点均值（整机 socket 数，读起来就是「这一桶里平均有多少连接」）。
			if b.connCount > 0 {
				connEstList[i] = b.connEstSum / b.connCount
				connTotalList[i] = b.connTotalSum / b.connCount
				connUDPList[i] = b.connUDPSum / b.connCount
			}
		} else if i > 0 {
			// 空桶前向填充：保持曲线连续，避免无上报的时段被画成 0（会误读为「无流量/无负载」）。
			// 峰值同样前向填充——本档位下空桶意味着该区间没有采样点，任何取值都只是占位。
			cpuList[i] = cpuList[i-1]
			memUsedList[i] = memUsedList[i-1]
			memPercentList[i] = memPercentList[i-1]
			diskPercentList[i] = diskPercentList[i-1]
			rxMbpsList[i] = rxMbpsList[i-1]
			txMbpsList[i] = txMbpsList[i-1]
			usersList[i] = usersList[i-1]
			cpuMaxList[i] = cpuMaxList[i-1]
			memPercentMaxList[i] = memPercentMaxList[i-1]
			diskPercentMaxList[i] = diskPercentMaxList[i-1]
			rxMbpsMaxList[i] = rxMbpsMaxList[i-1]
			txMbpsMaxList[i] = txMbpsMaxList[i-1]
			usersMaxList[i] = usersMaxList[i-1]
			connEstList[i] = connEstList[i-1]
			connTotalList[i] = connTotalList[i-1]
			connUDPList[i] = connUDPList[i-1]
		}
	}

	util.OK(c, gin.H{
		"server_id":      id,
		"server_name":    srv.Name,
		"host":           srv.Host,
		"location":       srv.Location,
		"range":          timeRange,
		"timestamps":     timestamps,
		"timestamps_iso": timestampsISO,
		"cpu":            cpuList,
		"mem_percent":    memPercentList,
		"mem_used":       memUsedList,
		"mem_total":      lastMemTotal,
		"disk_percent":   diskPercentList,
		"disk_total":     lastDiskTotal,
		"rx_mbps":        rxMbpsList,
		"tx_mbps":        txMbpsList,
		"online_users":   usersList,
		// 连接数（整机 socket 数，桶内均值）：-1 = 该桶无数据（本列上线前的存量行、
		// 旧 agent、非 Linux 节点），前端丢点而不是画一条假的归零线。
		"conn_tcp_established": connEstList,
		"conn_tcp_total":       connTotalList,
		"conn_udp":             connUDPList,
		// 峰值（桶内原始采样点最大值，同单位同口径，与上面的均值一一对应）
		"cpu_max":          cpuMaxList,
		"mem_percent_max":  memPercentMaxList,
		"disk_percent_max": diskPercentMaxList,
		"rx_mbps_max":      rxMbpsMaxList,
		"tx_mbps_max":      txMbpsMaxList,
		"online_users_max": usersMaxList,
	})
}

// onlineIPEntry 在线用户条目（email 已归类：user=面板用户（已按用户合并去重、
// 回填真实邮箱）/ relay=中转内部账户 / other=自定义 email）。
type onlineIPEntry struct {
	Email  string   `json:"email"`
	Kind   string   `json:"kind"`
	Name   string   `json:"name,omitempty"` // kind=user 时的面板邮箱
	UserID uint64   `json:"user_id,omitempty"`
	IPs    []string `json:"ips"`
}

// mergeIPs 把 add 并入 dst（按 IP 去重，保序）。
func mergeIPs(dst, add []string) []string {
	seen := make(map[string]struct{}, len(dst)+len(add))
	for _, ip := range dst {
		seen[ip] = struct{}{}
	}
	for _, ip := range add {
		if ip == "" {
			continue
		}
		if _, dup := seen[ip]; dup {
			continue
		}
		seen[ip] = struct{}{}
		dst = append(dst, ip)
	}
	return dst
}

// AdminServerOnlineIPs GET /api/v1/admin/servers/:id/online-ips —— 节点当前在线用户
// 与连接源 IP（users 为空 = 无人在线或 agent 版本过旧未上报）。
// 数据源优先级：节点在线 → 网关内存快照（与 dashboard 在线人数同源同帧，0 滞后）；
// 主控刚重启尚无心跳且节点已回连 → servers.online_ips 列兜底（最近一次节流落库值）；
// 节点离线 → 内存快照已在 getter 处归零，无快照（主控重启后）也不再回退 DB 列，
// 否则会漏出重启前的冻结名单。
// 面板用户按统计键反解归类并合并：按入站区分统计键后同一用户每入站一个 email 条目，
// 合并为一行（IP 取并集）；email 回填用户真实邮箱，便于管理员辨认。
func (d *Deps) AdminServerOnlineIPs(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var srv models.Server
	if err := d.DB.First(&srv, id).Error; err != nil {
		util.Fail(c, 404, "服务器不存在")
		return
	}

	var raw []protocol.OnlineUserIPs
	haveMemory := false
	if d.Hub != nil {
		if m, ok := d.Hub.GetLatestMetrics(id); ok {
			// 有快照即以内存为准（在线=实时权威；离线=getter 已归零，不给死节点展示残影）；
			// 不能用 raw 为空判断回退，否则离线归零会被误判成"无快照"而漏出 DB 旧值。
			raw = m.OnlineIPs
			haveMemory = true
		}
	}
	// DB 列兜底仅对在线节点开放：主控重启后节点尚未回连时 DB 列是重启前的冻结名单，
	// 展示它就是残影；节点在线则列是最近一次节流落库值，兜底有意义。
	// Hub 为 nil（极端环境）保持旧行为回退，无法判定在线态时不凭空清数据。
	if !haveMemory && (d.Hub == nil || d.Hub.IsOnline(id)) && srv.OnlineIPs != "" && srv.OnlineIPs != "null" {
		_ = json.Unmarshal([]byte(srv.OnlineIPs), &raw)
	}

	entries := make([]onlineIPEntry, 0, len(raw))
	userIdx := make(map[uint64]int, len(raw))
	for _, e := range raw {
		if uid, _, ok := xray.ParseUserEmailAny(e.Email); ok {
			// 同一商业用户跨入站的多条快照合并为一行（IP 并集去重）
			if idx, dup := userIdx[uid]; dup {
				entries[idx].IPs = mergeIPs(entries[idx].IPs, e.IPs)
				continue
			}
			userIdx[uid] = len(entries)
			entries = append(entries, onlineIPEntry{Email: e.Email, Kind: "user", UserID: uid, IPs: e.IPs})
			continue
		}
		entry := onlineIPEntry{Email: e.Email, Kind: "other", IPs: e.IPs}
		if _, _, isRelay := xray.ParseRelayEmail(e.Email); isRelay ||
			(strings.HasPrefix(e.Email, "relay-") && strings.HasSuffix(e.Email, "@panel.local")) {
			entry.Kind = "relay" // 机间中继内部账户（relay.in_X.out_Y@panel.local 等），非面板用户
		}
		entries = append(entries, entry)
	}

	if len(userIdx) > 0 {
		ids := make([]uint64, 0, len(userIdx))
		for uid := range userIdx {
			ids = append(ids, uid)
		}
		var users []models.User
		d.DB.Select("id, email").Where("id IN ?", ids).Find(&users)
		byID := make(map[uint64]models.User, len(users))
		for _, u := range users {
			byID[u.ID] = u
		}
		for i := range entries {
			if entries[i].Kind != "user" {
				continue
			}
			if u, ok := byID[entries[i].UserID]; ok {
				entries[i].Name = u.Email
				if u.Email != "" {
					entries[i].Email = u.Email // 统计键是合成格式，展示回填真实邮箱
				}
			}
		}
	}

	util.OK(c, gin.H{"online_users": len(entries), "users": entries})
}

// userRateEntry 单条（用户, 入站）瞬时速率（2026-11-01 快车道）。
type userRateEntry struct {
	Email       string  `json:"email"`       // 展示邮箱：面板用户回填真实邮箱，其余为统计键原样
	StatsEmail  string  `json:"stats_email"` // 统计键 u<uid>.i<iid>@panel.local
	UserID      uint64  `json:"user_id,omitempty"`
	InboundID   uint64  `json:"inbound_id"`   // 0 = 旧统计键（user-<uid>@panel.local）无法反解入站
	InboundTag  string  `json:"inbound_tag"`  // 入站 xray tag（已删除的入站为空）
	InboundName string  `json:"inbound_name"` // 入站名称（Remark），空则前端退回 tag
	Up          float64 `json:"up"`           // 字节/秒
	Down        float64 `json:"down"`
}

// userRateInbound 速率快照里出现过的入站（供前端筛选下拉）。
type userRateInbound struct {
	ID   uint64 `json:"id"`
	Tag  string `json:"tag"`
	Name string `json:"name"`
}

// AdminServerUserRates GET /api/v1/admin/servers/:id/user-rates —— 节点在线用户的实时上下行速率。
//
// 纯内存读（网关最新快照），不向节点发起任何 RPC；速率不落库，故 sampled_at 是该帧的到达
// 时刻而非查询时刻。supported=false 表示节点从未发过快车道帧（旧 agent），前端据此隐藏
// 速率列与入站筛选，面板行为退回今天的样子。
func (d *Deps) AdminServerUserRates(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var srv models.Server
	if err := d.DB.First(&srv, id).Error; err != nil {
		util.Fail(c, 404, "服务器不存在")
		return
	}

	var rates []protocol.UserRatePayload
	supported := false
	sampledAt := int64(0)
	if d.Hub != nil {
		if m, ok := d.Hub.GetLatestMetrics(id); ok && m != nil {
			rates = m.UserRates
			ts := m.OnlineAt
			if ts.IsZero() {
				ts = m.MetricsAt
			}
			if !ts.IsZero() {
				supported = true
				sampledAt = ts.Unix()
			}
		}
	}

	entries := make([]userRateEntry, 0, len(rates))
	inboundIDs := make(map[uint64]struct{}, len(rates))
	userIDs := make(map[uint64]struct{}, len(rates))
	for _, r := range rates {
		e := userRateEntry{Email: r.Email, StatsEmail: r.Email, Up: r.Up, Down: r.Down}
		if uid, iid, ok := xray.ParseUserEmailAny(r.Email); ok {
			e.UserID = uid
			e.InboundID = iid
			userIDs[uid] = struct{}{}
			if iid > 0 {
				inboundIDs[iid] = struct{}{}
			}
		}
		entries = append(entries, e)
	}

	// 回填真实邮箱与入站名称：统计键是合成格式，直接展示 u1.i3@panel.local 对管理员没有意义。
	if len(userIDs) > 0 {
		ids := make([]uint64, 0, len(userIDs))
		for uid := range userIDs {
			ids = append(ids, uid)
		}
		var users []models.User
		d.DB.Select("id, email").Where("id IN ?", ids).Find(&users)
		byID := make(map[uint64]string, len(users))
		for _, u := range users {
			byID[u.ID] = u.Email
		}
		for i := range entries {
			if entries[i].UserID == 0 {
				continue
			}
			if email, ok := byID[entries[i].UserID]; ok && email != "" {
				entries[i].Email = email
			}
		}
	}

	var inbounds []userRateInbound
	if len(inboundIDs) > 0 {
		ids := make([]uint64, 0, len(inboundIDs))
		for iid := range inboundIDs {
			ids = append(ids, iid)
		}
		var list []models.Inbound
		d.DB.Select("id, tag, remark").Where("id IN ?", ids).Find(&list)
		byID := make(map[uint64]models.Inbound, len(list))
		for _, inb := range list {
			byID[inb.ID] = inb
		}
		for i := range entries {
			if inb, ok := byID[entries[i].InboundID]; ok {
				entries[i].InboundTag = inb.Tag
				entries[i].InboundName = inb.Remark
			}
		}
		for iid := range inboundIDs {
			inb := byID[iid]
			inbounds = append(inbounds, userRateInbound{ID: iid, Tag: inb.Tag, Name: inb.Remark})
		}
		sort.Slice(inbounds, func(i, j int) bool {
			if inbounds[i].Name != inbounds[j].Name {
				return inbounds[i].Name < inbounds[j].Name
			}
			return inbounds[i].Tag < inbounds[j].Tag
		})
	}

	util.OK(c, gin.H{
		"supported":  supported,
		"sampled_at": sampledAt,
		"inbounds":   inbounds,
		"rates":      entries,
	})
}
