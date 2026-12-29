package api

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/acdc-awa/xpanel/internal/master/protocols"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/master/xray"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// inboundView 入站对外结构。
type inboundView struct {
	ID                 uint64     `json:"id"`
	ServerID           uint64     `json:"server_id"`
	ServerName         string     `json:"server_name"`
	Tag                string     `json:"tag"`
	Protocol           string     `json:"protocol"`
	Port               int        `json:"port"`
	Listen             string     `json:"listen"`
	SettingsJSON       string     `json:"settings_json"`
	StreamSettings     string     `json:"stream_settings"`
	Sniffing           string     `json:"sniffing"`
	Ratio              float64    `json:"ratio"`
	TotalGB            int64      `json:"total_gb"`
	Up                 int64      `json:"up"`   // 本周期已用字节（自上次 traffic_reset 清零以来；tunnel 入站同样计数）
	Down               int64      `json:"down"` // 与 TotalGB 同口径：限额判定就是 up+down 对配额
	ExpiryTime         *time.Time `json:"expiry_time,omitempty"`
	Enabled            bool       `json:"enabled"`
	Type               string     `json:"type"`                        // user / tunnel（forward 仅存量）
	TargetInboundID    *uint64    `json:"target_inbound_id,omitempty"` // 四层直通目标落地入站 ID
	TargetAddress      string     `json:"target_address,omitempty"`    // 手动指定的外部目标地址
	TargetPort         int        `json:"target_port,omitempty"`       // 手动指定的外部目标端口
	CertID          *uint64    `json:"cert_id,omitempty"`       // 绑定的证书
	Flow            string     `json:"flow"`                    // 入站级流控（空=无流控 / xtls-rprx-vision；none 为存量别名）
	Remark          string     `json:"remark,omitempty"`        // 入站备注/通道名称
	TrafficReset    string     `json:"traffic_reset,omitempty"` // 重置周期
	CreatedAt       time.Time  `json:"created_at"`
}

// inboundForm 入站创建/更新表单（透传 JSON）。
type inboundForm struct {
	ID              uint64     `json:"id"` // 预览编辑已存在入站时透传（AP 授权解析用；创建时忽略）
	ServerID        uint64     `json:"server_id" binding:"required"`
	Tag             string     `json:"tag" binding:"required,max=64"`
	Protocol        string     `json:"protocol" binding:"required"`
	Port            int        `json:"port"` // IP:Port 监听时要求 1-65535；UDS 监听时归一化为 0
	Listen          string     `json:"listen"`
	Remark          string     `json:"remark"`                // 入站备注/通道名称
	TrafficReset    string     `json:"traffic_reset"`         // 重置周期 (never / daily / weekly / monthly)
	SettingsJSON    string     `json:"settings_json"`         // 协议 settings（透传）
	StreamSettings  string     `json:"stream_settings"`       // 传输 streamSettings（透传）
	Sniffing        string     `json:"sniffing"`              // 嗅探（透传）
	Ratio           float64    `json:"ratio"`
	TotalGB         int64      `json:"total_gb"`              // J9：入站总流量上限（GB，0=不限）
	ExpiryTime      *time.Time `json:"expiry_time,omitempty"` // J9：入站到期时间
	Type            string     `json:"type"`                  // user / tunnel（forward 仅存量）
	TargetInboundID *uint64    `json:"target_inbound_id"`     // 四层直通目标落地入站 ID
	TargetAddress   string     `json:"target_address"`        // 手动指定的外部目标地址
	TargetPort      int        `json:"target_port"`           // 手动指定的外部目标端口
	CertID          *uint64    `json:"cert_id"`               // 绑定证书（T5 校验存在性）
	Flow            string     `json:"flow"`                  // 入站级流控（空=无流控 / xtls-rprx-vision；none 为存量别名）
}

func normalizeInboundType(protocol, currentType string) string {
	switch protocol {
	case models.ProtocolTunnel:
		return models.InboundTypeTunnel
	default:
		return models.InboundTypeUser
	}
}

func toInboundView(i *models.Inbound, serverName string) inboundView {
	return inboundView{
		ID: i.ID, ServerID: i.ServerID, ServerName: serverName,
		Tag: i.Tag, Protocol: i.Protocol, Port: i.Port,
		Listen: i.Listen, SettingsJSON: i.SettingsJSON,
		StreamSettings: i.StreamSettings, Sniffing: i.Sniffing,
		Ratio: i.Ratio, TotalGB: i.Total, ExpiryTime: i.ExpiryTime,
		Up: i.Up, Down: i.Down,
		Enabled: i.Enabled, CreatedAt: i.CreatedAt,
		Type:            i.Type,
		TargetInboundID: i.TargetInboundID, TargetAddress: i.TargetAddress, TargetPort: i.TargetPort,
		CertID: i.CertID, Flow: i.Flow,
		Remark: i.Remark, TrafficReset: i.TrafficReset,
	}
}

// AdminInbounds GET /api/v1/admin/inbounds?server_id=
func (d *Deps) AdminInbounds(c *gin.Context) {
	q := d.DB.Model(&models.Inbound{})
	if sid := c.Query("server_id"); sid != "" {
		if id, err := strconv.ParseUint(sid, 10, 64); err == nil {
			q = q.Where("server_id = ?", id)
		}
	}
	if typ := c.Query("type"); typ != "" {
		q = q.Where("type = ?", typ)
	}
	var list []models.Inbound
	if err := q.Order("id DESC").Find(&list).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}

	serverMap := make(map[uint64]string)
	if len(list) > 0 {
		var sids []uint64
		for _, item := range list {
			sids = append(sids, item.ServerID)
		}
		var servers []models.Server
		d.DB.Where("id IN ?", sids).Find(&servers)
		for _, s := range servers {
			serverMap[s.ID] = s.Name
		}
	}

	items := make([]inboundView, 0, len(list))
	for i := range list {
		v := toInboundView(&list[i], serverMap[list[i].ServerID])
		items = append(items, v)
	}
	util.OK(c, gin.H{"items": items})
}

// AdminCreateInbound POST /api/v1/admin/inbounds
func (d *Deps) AdminCreateInbound(c *gin.Context) {
	var req inboundForm
	if !util.BindJSON(c, &req) {
		return
	}
	var srv models.Server
	if err := d.DB.First(&srv, req.ServerID).Error; err != nil {
		util.BadRequest(c, "服务器不存在")
		return
	}
	if err := xray.ValidateInbound(req.SettingsJSON, req.StreamSettings, req.Sniffing); err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	if req.Type != "" && !validInboundType(req.Type) {
		util.BadRequest(c, "入站类型仅支持 user / tunnel")
		return
	}

	// 协议与类型权威归一化
	req.Type = normalizeInboundType(req.Protocol, req.Type)
	effType := req.Type
	if effType == models.InboundTypeTunnel {
		req.Protocol = models.ProtocolTunnel
	}
	if effType != models.InboundTypeTunnel {
		if err := checkVlessDecryption(req.Protocol, effType, req.SettingsJSON); err != nil {
			util.BadRequest(c, err.Error())
			return
		}
	}
	// U15：创建校验闭环——协议白名单 / tag 非空且同服务器唯一 / CertID 存在性
	if !validInboundProtocol(req.Protocol) {
		util.BadRequest(c, "不支持的协议: "+req.Protocol+"（支持 vless / hysteria / tunnel）")
		return
	}
	// TLS 入站必须有服务端证书来源（托管证书或成对路径），否则节点加载配置直接失败。
	if err := xray.ValidateTLSCertSource(req.StreamSettings, req.CertID, req.Protocol); err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	if strings.TrimSpace(req.Tag) == "" || len(req.Tag) > 64 {
		util.BadRequest(c, "入站标签需为 1-64 字符")
		return
	}
	var tagCnt int64
	d.DB.Model(&models.Inbound{}).Where("server_id = ? AND tag = ?", req.ServerID, req.Tag).Count(&tagCnt)
	if tagCnt > 0 {
		util.BadRequest(c, "该服务器上已存在同名入站标签")
		return
	}
	// 目标存在性校验；acceptProxyProtocol 配对挪到主记录写库成功之后执行，
	// 避免后续校验失败（400）时落地入站已被改写并重推配置。
	var ensureTarget *models.Inbound
	if req.TargetInboundID != nil && *req.TargetInboundID > 0 {
		var targetInb models.Inbound
		if err := d.DB.First(&targetInb, *req.TargetInboundID).Error; err != nil {
			util.BadRequest(c, "目标落地入站不存在")
			return
		}
		ensureTarget = &targetInb
	}
	if req.TargetPort < 0 || req.TargetPort > 65535 {
		util.BadRequest(c, "目标端口需在 0-65535 之间")
		return
	}
	if req.Flow != "" && !validInboundFlow(req.Flow) {
		util.BadRequest(c, "入站流控仅支持空（无流控）/ xtls-rprx-vision")
		return
	}
	if req.Ratio < 0 {
		util.BadRequest(c, "流量倍率不能为负数")
		return
	}
	if req.TotalGB < 0 {
		util.BadRequest(c, "流量上限不能为负数（0=不限）")
		return
	}
	if !xray.InboundUsesTLS(req.Protocol, req.Type, req.StreamSettings) {
		req.CertID = nil // 非 TLS 入站不持久化托管证书引用，防止证书显示被占用
	} else if req.CertID != nil && *req.CertID != 0 {
		var cert models.Cert
		if err := d.DB.First(&cert, *req.CertID).Error; err != nil {
			util.BadRequest(c, "绑定证书不存在")
			return
		}
	} else if req.CertID != nil {
		req.CertID = nil // 显式 0 = 未绑定，落库保持 NULL
	}
	// 监听地址与端口校验（含 UDS 路径合法性、同机 UDS 归一化判重、普通端口范围与判重）
	normListen, normPort, listenErr := d.validateInboundListenAndPort(req.ServerID, 0, req.Protocol, req.Listen, req.Port, req.StreamSettings)
	if listenErr != "" {
		util.BadRequest(c, listenErr)
		return
	}
	resetPolicy := strings.ToLower(strings.TrimSpace(req.TrafficReset))
	if resetPolicy == "" {
		resetPolicy = "never"
	}
	inb := models.Inbound{
		ServerID: req.ServerID, Tag: req.Tag, Protocol: req.Protocol,
		Port: normPort, Listen: normListen,
		Remark:       strings.TrimSpace(req.Remark),
		TrafficReset: resetPolicy,
		SettingsJSON: req.SettingsJSON, StreamSettings: req.StreamSettings,
		Sniffing: req.Sniffing, Ratio: req.Ratio,
		Total: req.TotalGB, ExpiryTime: utcPtr(req.ExpiryTime), Enabled: true,
		Type:            req.Type,
		TargetInboundID: req.TargetInboundID, TargetAddress: req.TargetAddress, TargetPort: req.TargetPort,
		CertID: req.CertID,
		Flow:   req.Flow,
	}
	// Type 空 = user（与模型默认一致）
	if inb.Type == "" {
		inb.Type = models.InboundTypeUser
	}
	// 字段声明交叉规则（S4）：协议强约束与安全层互斥，返回结构化问题便于前端定位。
	if issues := protocols.ValidateInboundFields(&inb); len(issues) > 0 {
		util.BadRequestIssues(c, "入站字段校验未通过", issues)
		return
	}
	if msg := validateTunnelPPAndTarget(&inb, ensureTarget); msg != "" {
		util.BadRequest(c, msg)
		return
	}
	if err := d.DB.Create(&inb).Error; err != nil {
		util.ServerError(c, "创建失败")
		return
	}
	// C2：直通的派生出口 tag 早查晚截——落库前先拒绝撞名（避免建出一条永远连不上的直通），
	// 落库后立刻对账把派生出口与转发规则建出来。对账失败即回滚刚建的入站（fail-closed）。
	if services.IsTunnelInbound(&inb) {
		if msg := d.tunnelOutboundTagConflict(inb.ServerID, inb.Tag, 0); msg != "" {
			_ = d.DB.Delete(&models.Inbound{}, inb.ID).Error
			util.BadRequest(c, msg)
			return
		}
		if msg := d.ensureTunnelDerived(inb.ServerID); msg != "" {
			_ = d.DB.Delete(&models.Inbound{}, inb.ID).Error
			_ = services.EnsureTunnelDerivedObjects(d.DB, inb.ServerID)
			util.BadRequest(c, msg)
			return
		}
	}
	// P2-8 配对：主记录落库后按「指向该落地的已启用直通」重算接收侧开关（开、关都同步）。
	if ensureTarget != nil {
		d.syncTargetProxyProtocolByID(ensureTarget.ID)
	}
	// GORM 零值陷阱：Ratio 带 default:1，Create 时显式 0（免费入站）会被当零值
	// 跳过而落成列默认 1，需补一次显式写（更新路径走 map 赋值无此问题）。
	if req.Ratio == 0 {
		if err := d.DB.Model(&models.Inbound{}).Where("id = ?", inb.ID).UpdateColumn("ratio", 0).Error; err != nil {
			util.ServerError(c, "创建失败")
			return
		}
		inb.Ratio = 0
	}
	// 托管证书由 nodegate.PushPending 在发送 MsgPushConfig 前经 CertSyncer 同步推齐并等待回执；
	// 推送失败会暂缓下发配置，不再在证书未落盘时强行重启 xray。
	if err := d.enqueueConfig(req.ServerID); err != nil {
		pushFail(c, req.ServerID, err)
		return
	}
	util.OK(c, gin.H{"inbound": toInboundView(&inb, srv.Name)})
}

// AdminUpdateInbound PUT /api/v1/admin/inbounds/:id
func (d *Deps) AdminUpdateInbound(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var inb models.Inbound
	if err := d.DB.First(&inb, id).Error; err != nil {
		util.Fail(c, 404, "入站不存在")
		return
	}
	// 原文快照：下面会就地改写 inb（settings/protocol/type/target 等），而「是否真的改了
	// Xray 运行期字段」必须与库里旧值比，不能与改写后的内存值比。
	origInbound := inb
	// 目标变更/解绑时要把旧落地的接收侧开关也重算一次，否则旧落地会永久带着 acceptProxyProtocol。
	prevTargetID := uint64(0)
	if inb.TargetInboundID != nil {
		prevTargetID = *inb.TargetInboundID
	}
	var req struct {
		Tag                *string         `json:"tag"`
		Protocol           *string         `json:"protocol"`
		Port               *int            `json:"port"`
		Listen             *string         `json:"listen"`
		Remark             *string         `json:"remark"`
		TrafficReset       *string         `json:"traffic_reset"`
		SettingsJSON       *string         `json:"settings_json"`
		StreamSettings     *string         `json:"stream_settings"`
		Sniffing           *string         `json:"sniffing"`
		Ratio              *float64        `json:"ratio"`
		TotalGB            *int64          `json:"total_gb"`
		ExpiryTime         json.RawMessage `json:"expiry_time"` // 三元：字段缺省=不动 / null=清空 / 字符串=设置
		Enabled            *bool           `json:"enabled"`
		Type               *string         `json:"type"`
		TargetInboundID    *uint64         `json:"target_inbound_id"` // nil 不更新；显式传 0 解绑
		TargetAddress      *string         `json:"target_address"`
		TargetPort         *int            `json:"target_port"`
		CertID          json.RawMessage `json:"cert_id"` // 三元：缺省=不动 / null 或 0=解绑 / 正整数=绑定
		Flow            *string         `json:"flow"`    // 入站级流控（nil 不更新；空串=无流控）
	}
	if !util.BindJSON(c, &req) {
		return
	}
	// 校验 JSON 有效性
	sj := inb.SettingsJSON
	if req.SettingsJSON != nil {
		sj = *req.SettingsJSON
	}
	ss := inb.StreamSettings
	if req.StreamSettings != nil {
		ss = *req.StreamSettings
	}
	sn := inb.Sniffing
	if req.Sniffing != nil {
		sn = *req.Sniffing
	}
	if err := xray.ValidateInbound(sj, ss, sn); err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	// VLESS Encryption（vlessenc 安全层）保存期校验：按本次请求生效的 protocol/type 判定
	//（一期仅转发入站；user→relay 切换放行、relay→user 携带 encryption 则拒绝）
	effProto := inb.Protocol
	if req.Protocol != nil {
		effProto = *req.Protocol
	}
	effType := inb.Type
	if req.Type != nil {
		if !validInboundType(*req.Type) {
			util.BadRequest(c, "入站类型仅支持 user / tunnel")
			return
		}
		effType = *req.Type
	}
	effType = normalizeInboundType(effProto, effType)

	if effType != models.InboundTypeTunnel {
		if err := checkVlessDecryption(effProto, effType, sj); err != nil {
			util.BadRequest(c, err.Error())
			return
		}
	}

	// 协议白名单（按「本次生效的协议」判定）：既拦新建的退役协议（socks/http/mixed），
	// 也拦对存量退役行的编辑——协议注册表里只有仍在维护的协议。
	if !validInboundProtocol(effProto) {
		util.BadRequest(c, "不支持的协议: "+effProto+"（支持 vless / hysteria / tunnel）")
		return
	}
	certIDSet, reqCertID, certParseErr := parseOptionalCertID(req.CertID)
	if certParseErr != nil {
		util.BadRequest(c, certParseErr.Error())
		return
	}
	// TLS 入站必须有服务端证书来源：本次未传 cert_id 时沿用库内既有绑定；
	// 若终态不再启用 TLS（如切到 reality / none / tunnel），自动解绑并清掉残留 cert_id。
	effCertProtocol := effProto
	if effType == models.InboundTypeTunnel {
		effCertProtocol = models.ProtocolTunnel // 直通无安全层，按终态协议判定
	}
	effUsesTLS := xray.InboundUsesTLS(effCertProtocol, effType, ss)
	effCertID := inb.CertID
	if certIDSet {
		effCertID = reqCertID
	}
	if !effUsesTLS {
		effCertID = nil
	}
	if err := xray.ValidateTLSCertSource(ss, effCertID, effCertProtocol); err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	// U15：更新校验闭环——tag 非空/同服务器唯一 / 协议白名单 / CertID 存在性
	if req.Tag != nil {
		t := strings.TrimSpace(*req.Tag)
		if t == "" || len(t) > 64 {
			util.BadRequest(c, "入站标签需为 1-64 字符")
			return
		}
		var tagCnt int64
		d.DB.Model(&models.Inbound{}).Where("server_id = ? AND tag = ? AND id != ?", inb.ServerID, t, id).Count(&tagCnt)
		if tagCnt > 0 {
			util.BadRequest(c, "该服务器上已存在同名入站标签")
			return
		}
	}
	// ISSUE-13：更新接口补充监听/端口范围 / type / flow 等语义校验。
	if req.Type != nil && !validInboundType(*req.Type) {
		util.BadRequest(c, "入站类型仅支持 user / tunnel")
		return
	}
	if req.Flow != nil && *req.Flow != "" && !validInboundFlow(*req.Flow) {
		util.BadRequest(c, "入站流控仅支持空（无流控）/ xtls-rprx-vision")
		return
	}
	if req.Ratio != nil && *req.Ratio < 0 {
		util.BadRequest(c, "流量倍率不能为负数")
		return
	}
	if req.TotalGB != nil && *req.TotalGB < 0 {
		util.BadRequest(c, "流量上限不能为负数（0=不限）")
		return
	}
	if effUsesTLS && certIDSet && reqCertID != nil && *reqCertID != 0 {
		var cert models.Cert
		if err := d.DB.First(&cert, *reqCertID).Error; err != nil {
			util.BadRequest(c, "绑定证书不存在")
			return
		}
	}
	effListen := inb.Listen
	if req.Listen != nil {
		effListen = *req.Listen
	}
	effPort := inb.Port
	if req.Port != nil {
		effPort = *req.Port
	}
	// 被出站或直通管道引用的入站禁止切换为 UDS 监听
	if !origInbound.IsUDS() && models.IsUDSListen(effListen) {
		var refOutCnt int64
		d.DB.Model(&models.ServerOutbound{}).Where("inbound_ref = ?", id).Count(&refOutCnt)
		if refOutCnt > 0 {
			util.BadRequest(c, "该入站已被 "+strconv.FormatInt(refOutCnt, 10)+" 个中转出站引用，不能切换为 Unix Domain Socket 监听，请先解除引用")
			return
		}
		var refTunCnt int64
		d.DB.Model(&models.Inbound{}).Where("(type IN ? OR protocol = ?) AND target_inbound_id = ?", []string{models.InboundTypeTunnel, models.InboundTypeForward}, models.ProtocolTunnel, id).Count(&refTunCnt)
		if refTunCnt > 0 {
			util.BadRequest(c, "该入站已被 "+strconv.FormatInt(refTunCnt, 10)+" 个四层直通管道引用为落地目标，不能切换为 Unix Domain Socket 监听，请先解除连线")
			return
		}
	}
	effProtoForListen := effProto
	if effType == models.InboundTypeTunnel {
		effProtoForListen = models.ProtocolTunnel
	}
	normListen, normPort, listenErr := d.validateInboundListenAndPort(inb.ServerID, id, effProtoForListen, effListen, effPort, ss)
	if listenErr != "" {
		util.BadRequest(c, listenErr)
		return
	}

	updates := map[string]any{}
	if req.Tag != nil {
		updates["tag"] = *req.Tag
	}
	if req.Protocol != nil {
		updates["protocol"] = *req.Protocol
	}
	if req.Listen != nil || models.IsUDSListen(normListen) {
		updates["listen"] = normListen
	}
	if req.Port != nil || models.IsUDSListen(normListen) {
		updates["port"] = normPort
	}
	if req.SettingsJSON != nil {
		updates["settings_json"] = sj
		inb.SettingsJSON = sj
	}
	if req.StreamSettings != nil {
		updates["stream_settings"] = *req.StreamSettings
	}
	if req.Sniffing != nil {
		updates["sniffing"] = *req.Sniffing
	}
	if req.Ratio != nil {
		updates["ratio"] = *req.Ratio
	}
	if req.TotalGB != nil {
		updates["total"] = *req.TotalGB
	}
	if req.ExpiryTime != nil && len(req.ExpiryTime) > 0 && string(req.ExpiryTime) != "null" {
		var s string
		if err := json.Unmarshal(req.ExpiryTime, &s); err == nil && strings.TrimSpace(s) == "" {
			updates["expiry_time"] = nil
		} else {
			var t time.Time
			if err := json.Unmarshal(req.ExpiryTime, &t); err != nil {
				util.BadRequest(c, "到期时间格式错误（需 RFC3339，如 2026-12-31T23:59:59Z）")
				return
			}
			updates["expiry_time"] = t.UTC()
		}
	} else if req.ExpiryTime != nil && len(req.ExpiryTime) > 0 {
		updates["expiry_time"] = nil // 显式 null = 清空到期时间
	}
	if req.Enabled != nil {
		if !*req.Enabled && inb.Enabled {
			if d.refInboundProtected(c, id) || d.tunnelLandingProtected(c, id) {
				return
			}
		}
		updates["enabled"] = *req.Enabled
	}

	if req.Type != nil || req.Protocol != nil {
		updates["type"] = effType
		if effType == models.InboundTypeTunnel && inb.Protocol != models.ProtocolTunnel && req.Protocol == nil {
			updates["protocol"] = models.ProtocolTunnel
			inb.Protocol = models.ProtocolTunnel
		}
		inb.Type = effType
	}
	// 目标存在性校验；acceptProxyProtocol 配对挪到主记录写库成功之后执行，
	// 避免后续校验失败（400）时落地入站已被改写并重推配置。
	var ensureTarget *models.Inbound
	if req.TargetInboundID != nil {
		if *req.TargetInboundID == 0 {
			updates["target_inbound_id"] = nil
			inb.TargetInboundID = nil
		} else {
			if *req.TargetInboundID == inb.ID {
				util.BadRequest(c, "目标入站不能为自身")
				return
			}
			var targetInb models.Inbound
			if err := d.DB.First(&targetInb, *req.TargetInboundID).Error; err != nil {
				util.BadRequest(c, "目标落地入站不存在")
				return
			}
			ensureTarget = &targetInb
			updates["target_inbound_id"] = *req.TargetInboundID
			inb.TargetInboundID = req.TargetInboundID
		}
	}
	if req.TargetAddress != nil {
		updates["target_address"] = *req.TargetAddress
		inb.TargetAddress = *req.TargetAddress
	}
	if req.TargetPort != nil {
		if *req.TargetPort < 0 || *req.TargetPort > 65535 {
			util.BadRequest(c, "目标端口需在 0-65535 之间")
			return
		}
		updates["target_port"] = *req.TargetPort
		inb.TargetPort = *req.TargetPort
	}
	if !effUsesTLS {
		if inb.CertID != nil {
			updates["cert_id"] = nil
		}
	} else if certIDSet {
		if reqCertID == nil {
			updates["cert_id"] = nil
		} else {
			updates["cert_id"] = *reqCertID
		}
	}
	if req.Flow != nil {
		updates["flow"] = *req.Flow
	}
	if req.Remark != nil {
		updates["remark"] = strings.TrimSpace(*req.Remark)
		inb.Remark = strings.TrimSpace(*req.Remark)
	}
	if req.TrafficReset != nil {
		resetPolicy := strings.ToLower(strings.TrimSpace(*req.TrafficReset))
		if resetPolicy == "" {
			resetPolicy = "never"
		}
		updates["traffic_reset"] = resetPolicy
		inb.TrafficReset = resetPolicy
	}
	oldTag := inb.Tag
	// 字段声明交叉规则（S4）：用「更新后的终态」校验，避免只校验本次提交的字段。
	candidate := inb
	if req.Tag != nil {
		candidate.Tag = *req.Tag
	}
	if req.Protocol != nil {
		candidate.Protocol = *req.Protocol
	}
	candidate.Port = normPort
	candidate.Listen = normListen
	if req.SettingsJSON != nil {
		candidate.SettingsJSON = sj
	}
	if req.StreamSettings != nil {
		candidate.StreamSettings = *req.StreamSettings
	}
	if req.Sniffing != nil {
		candidate.Sniffing = *req.Sniffing
	}
	if req.Flow != nil {
		candidate.Flow = *req.Flow
	}
	candidate.Type = effType
	if effType == models.InboundTypeTunnel {
		candidate.Protocol = models.ProtocolTunnel
	}
	if issues := protocols.ValidateInboundFields(&candidate); len(issues) > 0 {
		util.BadRequestIssues(c, "入站字段校验未通过", issues)
		return
	}
	targetForCheck := ensureTarget
	if targetForCheck == nil && candidate.TargetInboundID != nil && *candidate.TargetInboundID > 0 {
		var existingTarget models.Inbound
		if err := d.DB.First(&existingTarget, *candidate.TargetInboundID).Error; err == nil {
			targetForCheck = &existingTarget
		}
	}
	if msg := validateTunnelPPAndTarget(&candidate, targetForCheck); msg != "" {
		util.BadRequest(c, msg)
		return
	}
	if len(updates) > 0 {
		if err := d.DB.Model(&inb).Updates(updates).Error; err != nil {
			util.ServerError(c, "更新失败")
			return
		}
		// 级联改名：若入站 Tag 发生改名，同步更新本服务器上引用该 Tag 的路由规则（含多标签规则），杜绝拓扑隐藏或规则悬空
		if req.Tag != nil {
			newTag := *req.Tag
			if oldTag != "" && oldTag != newTag {
				d.renameInboundTagInRules(inb.ServerID, oldTag, newTag)
			}
		}
	}
	// C2：直通的目标变更 / tag 改名 / 启停 / 类型迁出都会改变它的派生出口与转发规则，这里统一对账
	// （改名级联的唯一落点：对账按 owner_inbound_id 认出旧行，把 tag 与规则的 inbound_tag 一起改写；
	// 当 tunnel 改回非直通形态时同样须触发对账以清理既有 owner 行）。
	// 先重读一次：上面的 Updates 走 map，内存里的 inb 可能还是旧值（例如本次刚把 type 改成 tunnel）。
	_ = d.DB.First(&inb, id)
	if services.IsTunnelInbound(&origInbound) || services.IsTunnelInbound(&inb) {
		d.ensureTunnelDerived(inb.ServerID)
	}
	// P2-8 配对：按「指向该落地的已启用直通」重算接收侧开关（开、关都同步）。
	// 目标变更/解绑时旧落地也要重算，否则旧落地会永久带着 acceptProxyProtocol。
	curTargetID := uint64(0)
	if inb.TargetInboundID != nil {
		curTargetID = *inb.TargetInboundID
	}
	if curTargetID != 0 {
		d.syncTargetProxyProtocolByID(curTargetID)
	}
	if prevTargetID != 0 && prevTargetID != curTargetID {
		d.syncTargetProxyProtocolByID(prevTargetID)
	}
	// 分级推送：仅当影响 Xray 运行期配置的字段**真的变了**才重推。
	// 不能只看请求里出现了哪些键——入站编辑器每次保存都整表回传，只改倍率/额度/备注
	// 也会带着 port/settings_json 等键进来，按「出现即推送」会把纯计费编辑变成一次冷更
	// （节点侧 RestartWithConfig 没有内容短路，每次都 Stop+Start）。
	hasXrayConfigChanges := xrayConfigChanged(origInbound, updates)
	if ensureTarget != nil {
		hasXrayConfigChanges = true
	}
	// 托管证书由 nodegate.PushPending 在发送 MsgPushConfig 前经 CertSyncer 同步推齐并等待回执；
	// 推送失败会暂缓下发配置。新配置确认生效后再由 CertGC 异步清理旧证书目录。
	if hasXrayConfigChanges {
		if err := d.enqueueConfig(inb.ServerID); err != nil {
			pushFail(c, inb.ServerID, err)
			return
		}
		// 若本次无需冷推（例如仅清理非 TLS 入站残留的 cert_id），可立即回收无引用目录；
		// 若已进入 pending 异步下发，旧证书目录须等 PushPending 成功后由 CertGC 回收。
		d.SyncServerCertsIfSynced(inb.ServerID)
		// 扇出：引用本入站的出站、以本入站为落地的四层直通都在别的服务器上，
		// 端点（地址/端口/凭据/传输层/证书）是生成期从本入站现场派生的，必须一并重推。
		// 源服务器已在上面推过，跳过以免对同一台重复下发触发两次 xray 重启。
		d.enqueueDependentServers([]uint64{inb.ID}, inb.ServerID)
	}
	var srv models.Server
	serverName := ""
	if err := d.DB.First(&srv, inb.ServerID).Error; err == nil {
		serverName = srv.Name
	}
	d.DB.First(&inb, id)
	util.OK(c, gin.H{"inbound": toInboundView(&inb, serverName)})
}

// AdminDeleteInbound DELETE /api/v1/admin/inbounds/:id
func (d *Deps) AdminDeleteInbound(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var inb models.Inbound
	if err := d.DB.First(&inb, id).Error; err != nil {
		util.Fail(c, 404, "入站不存在")
		return
	}
	// 四层直通落地保护：被直通管道（tunnel）引用为落地目标的入站禁止删除
	var tunnelCnt int64
	d.DB.Model(&models.Inbound{}).Where("(type IN ? OR protocol = ?) AND target_inbound_id = ?", []string{models.InboundTypeTunnel, models.InboundTypeForward}, models.ProtocolTunnel, id).Count(&tunnelCnt)
	if tunnelCnt > 0 {
		util.BadRequest(c, "该入站被 "+strconv.FormatInt(tunnelCnt, 10)+" 个四层直通管道引用为落地目标，无法删除，请先解除直通管道绑定")
		return
	}
	// U4：被出站引用（落地）的入站禁止删除——删除会导致引用方配置生成死锁
	if d.refInboundProtected(c, id) {
		return
	}
	// 接入点引用保护：被用户接入点直连引用的入站禁止删除（订阅管道断裂）
	var apCnt int64
	d.DB.Model(&models.UserAccessPoint{}).Where("target_inbound_id = ?", id).Count(&apCnt)
	if apCnt > 0 {
		util.BadRequest(c, "该入站被 "+strconv.FormatInt(apCnt, 10)+" 个用户接入点直连引用，无法删除，请先解除接入点连线")
		return
	}
	// 盒内路由规则引用保护：规则 InboundTag 为 JSON 数组或逗号/换行/分号分隔，与生成器同源解析精确匹配。
	// C2：该入站自己名下的派生直通规则不算"管理员引用"——它是直通的附属物，随直通一起删
	// （否则每个直通都会被自己派生出来的规则挡住，永远删不掉）。
	var rules []models.ServerRoutingRule
	if err := d.DB.Where("server_id = ?", inb.ServerID).Find(&rules).Error; err == nil {
		ruleCnt := int64(0)
		for _, r := range rules {
			// 派生规则（owner > 0）不算"管理员引用"：它是某个直通的附属物，随直通一起清理。
			// 不排除的话，每个直通都会被自己派生出来的规则挡住，永远删不掉。
			if r.OwnerInboundID > 0 {
				continue
			}
			for _, tg := range xray.ParseStringList(r.InboundTag) {
				if tg == inb.Tag {
					ruleCnt++
					break
				}
			}
		}
		if ruleCnt > 0 {
			util.BadRequest(c, "该入站被 "+strconv.FormatInt(ruleCnt, 10)+" 条路由规则引用，无法删除，请先删除对应规则")
			return
		}
	}
	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		// C2：连带删除该直通名下的派生出口与派生规则（出站删除还会级联规则，这里显式两清）
		if err := tx.Where("owner_inbound_id = ?", id).Delete(&models.ServerOutbound{}).Error; err != nil {
			return err
		}
		if err := tx.Where("owner_inbound_id = ?", id).Delete(&models.ServerRoutingRule{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Inbound{}, id).Error
	}); err != nil {
		util.ServerError(c, "删除失败")
		return
	}
	// 删除后没有管道再指向这个落地，接收侧开关要重算（否则落地会永久按 PP 解析而拒绝直连）。
	if inb.TargetInboundID != nil {
		d.syncTargetProxyProtocolByID(*inb.TargetInboundID)
	}
	if inb.ID > 0 {
		if err := d.enqueueConfig(inb.ServerID); err != nil {
			pushFail(c, inb.ServerID, err)
			return
		}
		// 入站删除后其引用证书可能已无人使用：仅在无待推送配置时立即 GC，否则等 PushPending 成功后由 CertGC 回收。
		d.SyncServerCertsIfSynced(inb.ServerID)
	}
	util.OK(c, gin.H{"deleted": id})
}

// AdminToggleInbound POST /api/v1/admin/inbounds/:id/toggle
func (d *Deps) AdminToggleInbound(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var inb models.Inbound
	if err := d.DB.First(&inb, id).Error; err != nil {
		util.Fail(c, 404, "入站不存在")
		return
	}
	// U4：停用被引用的落地入站同样禁止（生成器会产出指向不存在入站的 vnext）
	// P2-7：停用被已启用的四层直通管道引用的入站禁止
	if inb.Enabled && (d.refInboundProtected(c, id) || d.tunnelLandingProtected(c, id)) {
		return
	}
	inb.Enabled = !inb.Enabled
	if err := d.DB.Model(&inb).Update("enabled", inb.Enabled).Error; err != nil {
		util.ServerError(c, "更新失败")
		return
	}
	// C2：直通停用/启用要连带派生出口与转发规则的 enabled（历史上它们只随启用入站生成）
	if services.IsTunnelInbound(&inb) {
		d.ensureTunnelDerived(inb.ServerID)
		// 停用后这条管道不再发送 PPv2，落地的接收侧开关要跟着重算（启用时反之）。
		if inb.TargetInboundID != nil {
			d.syncTargetProxyProtocolByID(*inb.TargetInboundID)
		}
	}
	if err := d.enqueueConfig(inb.ServerID); err != nil {
		pushFail(c, inb.ServerID, err)
		return
	}
	util.OK(c, gin.H{"id": id, "enabled": inb.Enabled})
}

// refInboundProtected 检查入站是否被其他**已启用**出站 inbound_ref 引用（U4：删除/停用保护）。
// 只统计启用出站：C2 的派生出站会随直通入站停用而 enabled=false，此时它不再生成，
// 若仍计数会导致落地入站被永久锁死（停用直通后仍无法停用/删除落地）。
func (d *Deps) refInboundProtected(c *gin.Context, inbID uint64) bool {
	var cnt int64
	d.DB.Model(&models.ServerOutbound{}).Where("inbound_ref = ? AND enabled = ?", inbID, true).Count(&cnt)
	if cnt > 0 {
		util.BadRequest(c, "该入站被 "+strconv.FormatInt(cnt, 10)+" 个出站引用（落地），无法删除/停用，请先解除引用")
		return true
	}
	return false
}

// tunnelLandingProtected 检查入站是否被已启用的四层直通管道引用为落地目标（P2-7：停用保护）。
func (d *Deps) tunnelLandingProtected(c *gin.Context, inbID uint64) bool {
	var cnt int64
	d.DB.Model(&models.Inbound{}).Where("(type IN ? OR protocol = ?) AND target_inbound_id = ? AND enabled = ?", []string{models.InboundTypeTunnel, models.InboundTypeForward}, models.ProtocolTunnel, inbID, true).Count(&cnt)
	if cnt > 0 {
		util.BadRequest(c, "该入站被 "+strconv.FormatInt(cnt, 10)+" 个已启用的四层直通管道引用为落地目标，无法停用，请先停用或解除管道连线")
		return true
	}
	return false
}

// ppSender 指向同一落地入站的发送侧（直通管道或引用型出站）及其 PP 发送开关。
// 落地入站的接收侧是单条 TCP 监听器、REQUIRE 对每条连接生效，所以同一落地的所有
// 发送侧必须口径一致——有一条发 PP、另一条不发，后者必然连接失败。
type ppSender struct {
	Kind string // 展示用：「直通管道」/「出站引用」
	Tag  string
	Send bool
}

// landingPPSenders 收集指向某个落地入站的全部**已启用**发送侧。excludeOutboundID 用于
// 更新出站时排除自身（0 = 不排除）。查询失败返回 error：调用方必须区分「没有发送侧」
// 与「读不到发送侧」——后者绝不能据此清掉落地已有的接收开关。
func (d *Deps) landingPPSenders(targetInboundID, excludeOutboundID uint64) ([]ppSender, error) {
	if targetInboundID == 0 {
		return nil, nil
	}
	out := make([]ppSender, 0, 4)
	var pipes []models.Inbound
	if err := d.DB.Where("(type IN ? OR protocol = ?) AND target_inbound_id = ? AND enabled = ?",
		[]string{models.InboundTypeTunnel, models.InboundTypeForward}, models.ProtocolTunnel, targetInboundID, true).
		Find(&pipes).Error; err != nil {
		return nil, fmt.Errorf("查询指向落地入站 %d 的直通管道失败: %w", targetInboundID, err)
	}
	for i := range pipes {
		out = append(out, ppSender{Kind: "直通管道", Tag: pipes[i].Tag, Send: xray.TunnelSendProxyProtocol(&pipes[i])})
	}
	q := d.DB.Where("inbound_ref = ? AND enabled = ?", targetInboundID, true)
	if excludeOutboundID > 0 {
		q = q.Where("id != ?", excludeOutboundID)
	}
	var outs []models.ServerOutbound
	if err := q.Find(&outs).Error; err != nil {
		return nil, fmt.Errorf("查询指向落地入站 %d 的引用出站失败: %w", targetInboundID, err)
	}
	for i := range outs {
		out = append(out, ppSender{Kind: "出站引用", Tag: outs[i].Tag, Send: outs[i].SendProxyProtocol})
	}
	return out, nil
}

// checkProxyProtocolAgreement 校验「本发送侧的 PP 开关」与「其余指向同一落地的发送侧」是否一致。
// 返回空串表示一致（或没有其它发送侧，由本侧单独决定落地口径）；非空 = 拒绝原因。
// 这是保存时的唯一判定入口：不引入额外的冲突类型，只做一次布尔比对。
// 查询失败按「无法判定」放行（不阻断主操作），落地侧由 syncTargetProxyProtocol 的告警兜底。
func (d *Deps) checkProxyProtocolAgreement(targetInboundID uint64, selfSend bool, excludeOutboundID uint64, selfDesc string) string {
	if targetInboundID == 0 {
		return ""
	}
	peers, err := d.landingPPSenders(targetInboundID, excludeOutboundID)
	if err != nil {
		log.Printf("checkProxyProtocolAgreement: %v（跳过一致性校验）", err)
		return ""
	}
	for _, peer := range peers {
		if peer.Send == selfSend {
			continue
		}
		if peer.Send {
			return "该落地入站已被" + peer.Kind + "「" + peer.Tag + "」要求按 PROXY Protocol v2 接收：" +
				selfDesc + "必须同时开启 PROXY Protocol，否则落地会按 PP 解析本链路的连接而必然失败"
		}
		return "该落地入站已被" + peer.Kind + "「" + peer.Tag + "」按普通 TCP 连接（不发 PROXY Protocol）：" +
			selfDesc + "不能单独开启 PROXY Protocol，否则落地会把它当作普通 TCP 解析而必然失败"
	}
	return ""
}

// validateTunnelPPAndTarget 校验四层直通（tunnel）的 TCP/UDP 网络相容性与 PROXY Protocol 边界：
// 1. 纯 UDP 直通不允许显式开启 PROXY Protocol（Xray freedom 不区分 TCP/UDP，写入 PPv2 会破坏 UDP 首包）；
// 2. 指定目标入站时，双方支持的四层网络（TCP / UDP）必须有交集；
// 3. 开启 PROXY Protocol 时，目标入站必须支持接收（VLESS TCP 或含 TCP 的 Tunnel）。
func validateTunnelPPAndTarget(inb *models.Inbound, target *models.Inbound) string {
	if inb == nil || !services.IsTunnelInbound(inb) {
		return ""
	}
	if xray.TunnelNetwork(inb) == "udp" && xray.TunnelExplicitProxyProtocol(inb) {
		return "纯 UDP 直通不支持开启 PROXY Protocol（会破坏 UDP 首包），请关闭 PROXY Protocol 透传"
	}
	if target == nil {
		return ""
	}
	if target.IsUDS() {
		return "四层直通目标不能为 Unix Domain Socket 入站"
	}
	srcTCP, srcUDP := xray.InboundNetworks(inb)
	dstTCP, dstUDP := xray.InboundNetworks(target)
	if !(srcTCP && dstTCP) && !(srcUDP && dstUDP) {
		return "直通转发网络（" + xray.TunnelNetwork(inb) + "）与目标入站「" + target.Tag + "」支持的网络类型不兼容"
	}
	if xray.TunnelSendProxyProtocol(inb) && !xray.InboundSupportsAcceptPP(target) {
		return "目标入站「" + target.Tag + "」不支持接收 PROXY Protocol（仅 VLESS TCP 与含 TCP 的 Tunnel 支持），请先关闭直通的 PROXY Protocol 透传"
	}
	return ""
}

// syncTargetProxyProtocol 把落地入站的「接收侧 PROXY Protocol」与指向它的发送侧对齐（P2-8）。
// 发送侧 = 已启用且会发送 PPv2 的直通管道（streamSettings.proxy_protocol，缺省=开）
// 与已启用且开启开关的引用型出站（server_outbounds.send_proxy_protocol），取「或」。
// 只要还有一条发送侧发 PP，接收侧就必须保持开启；全部关闭/解绑/停用后要清掉——否则关掉
// 发送侧后落地仍按 PP 解析，链路必然断（2026-10-26 端到端验证复现）。多条发送侧共用一个
// 落地时取「或」，后保存的一条不会把另一条关掉。
// 只改 tcpSettings.acceptProxyProtocol（xray 的正式位置）；失败只记日志不回滚主操作。
func (d *Deps) syncTargetProxyProtocol(targetInb *models.Inbound) {
	if targetInb == nil || targetInb.ID == 0 {
		return
	}
	// 非 TCP / 不支持 acceptProxyProtocol 的落地（如 Hysteria 2、VLESS XHTTP、纯 UDP tunnel）
	// 绝不写入 tcpSettings.acceptProxyProtocol，避免污染配置。
	if !xray.InboundSupportsAcceptPP(targetInb) {
		return
	}
	senders, err := d.landingPPSenders(targetInb.ID, 0)
	if err != nil {
		log.Printf("syncTargetProxyProtocol: %v，跳过同步", err)
		return
	}
	want := false
	// 口径不一致时落地必然有链路连不上，这里留一条告警便于定位（保存路径已先行拒绝新增的不一致）。
	var dissent string
	for _, s := range senders {
		if s.Send {
			want = true
		} else if dissent == "" {
			dissent = s.Kind + "「" + s.Tag + "」"
		}
	}
	if want && dissent != "" {
		log.Printf("syncTargetProxyProtocol: 落地入站 %d(%s) 的发送侧口径不一致——已开启接收侧，但 %s 不会发送 PP，该链路将连接失败",
			targetInb.ID, targetInb.Tag, dissent)
	}

	var ssMap map[string]any
	if targetInb.StreamSettings != "" {
		if err := json.Unmarshal([]byte(targetInb.StreamSettings), &ssMap); err != nil {
			// 存量数据非法时不能整体覆写（会丢掉原 TLS/REALITY 配置），跳过并留痕
			log.Printf("syncTargetProxyProtocol: 入站 %d(%s) streamSettings 非法 JSON，跳过 PROXY Protocol 配对: %v", targetInb.ID, targetInb.Tag, err)
			return
		}
	}
	if ssMap == nil {
		ssMap = make(map[string]any)
	}
	var tcpS map[string]any
	if t, ok := ssMap["tcpSettings"].(map[string]any); ok {
		tcpS = t
	}
	tcpApp, _ := tcpS["acceptProxyProtocol"].(bool)

	// 顶层键是旧版面板的私有写法（xray 不识别，生成前会被规范化），这里只保留存量数据、不再新写。
	if tcpApp != want {
		if want {
			if tcpS == nil {
				tcpS = make(map[string]any)
				ssMap["tcpSettings"] = tcpS
			}
			tcpS["acceptProxyProtocol"] = true
		} else {
			delete(tcpS, "acceptProxyProtocol")
			if len(tcpS) == 0 {
				delete(ssMap, "tcpSettings")
			}
		}
		newSS, err := json.Marshal(ssMap)
		if err != nil {
			log.Printf("syncTargetProxyProtocol: 入站 %d(%s) streamSettings 序列化失败: %v", targetInb.ID, targetInb.Tag, err)
			return
		}
		targetInb.StreamSettings = string(newSS)
		if err := d.DB.Model(targetInb).Update("stream_settings", targetInb.StreamSettings).Error; err != nil {
			log.Printf("syncTargetProxyProtocol: 落地入站 %d(%s) 写库失败，PROXY Protocol 接收侧与直通管道不一致: %v", targetInb.ID, targetInb.Tag, err)
			return
		}
		if err := d.enqueueConfig(targetInb.ServerID); err != nil {
			log.Printf("syncTargetProxyProtocol: 落地入站 %d 所在服务器 %d 配置推送失败，落地侧改动待下次全量推送生效: %v", targetInb.ID, targetInb.ServerID, err)
		}
	}
}

// syncTargetProxyProtocolByID 按落地入站 ID 重新读取后同步（删除/停用直通时内存里的目标可能是旧快照）。
func (d *Deps) syncTargetProxyProtocolByID(targetID uint64) {
	if targetID == 0 {
		return
	}
	var target models.Inbound
	if err := d.DB.First(&target, targetID).Error; err != nil {
		return
	}
	d.syncTargetProxyProtocol(&target)
}

// AdminXrayKeys GET /api/v1/admin/xray/keys —— REALITY x25519 + shortId 一键生成。
func (d *Deps) AdminXrayKeys(c *gin.Context) {
	priv, pub, err := xray.GenerateKeys()
	if err != nil {
		util.ServerError(c, err.Error())
		return
	}
	util.OK(c, gin.H{
		"private_key": priv,
		"public_key":  pub,
		"short_id":    xray.GenerateShortID(),
	})
}

// AdminXrayVlessEnc GET /api/v1/admin/xray/vlessenc —— VLESS Encryption（ML-KEM-768）
// decryption/encryption 配对一键生成。
func (d *Deps) AdminXrayVlessEnc(c *gin.Context) {
	decryption, encryption, err := protocols.GenerateVlessEnc()
	if err != nil {
		util.ServerError(c, err.Error())
		return
	}
	util.OK(c, gin.H{"decryption": decryption, "encryption": encryption})
}

// checkVlessDecryption VLESS Encryption（vlessenc 安全层）保存期校验：
// settings_json.decryption 启用时预检完整点格式，避免配置推送后 agent 端 xray -test 才暴露。
func checkVlessDecryption(protocol, inboundType, settingsJSON string) error {
	if protocol != "vless" {
		return nil
	}
	dec, err := protocols.VlessDecryptionFromSettings(settingsJSON)
	if err != nil {
		return err
	}
	if !protocols.VlessEncEnabled(dec) {
		return nil
	}
	return protocols.ValidateVlessEncDecryption(dec)
}

// validInboundProtocol 入站协议白名单（支持已注册协议插件、四层直通 tunnel；Mixed / SOCKS5 / HTTP 已退役）。
func validInboundProtocol(p string) bool {
	if protocols.Find(p) != nil {
		return true
	}
	return p == models.ProtocolTunnel
}

// validInboundType 入站物理类型白名单。
// relay / forward 已退役：仅作为入参容忍值存在（老库脏数据 / 老前端回传），
// normalizeInboundType 会立刻归正为 user，不再有任何生成侧语义。
func validInboundType(t string) bool {
	switch t {
	case models.InboundTypeUser, models.InboundTypeRelay, models.InboundTypeTunnel, models.InboundTypeForward:
		return true
	}
	return false
}

// validInboundFlow 入站级流控白名单：空 = 无流控，xtls-rprx-vision = 开启。
// none 是「空」的存量别名（旧语义为显式关闭），只为老数据/老客户端保留。
func validInboundFlow(f string) bool {
	return f == "xtls-rprx-vision" || f == "none"
}

// validateInboundListenAndPort 统一校验并归一化入站监听地址与端口（支持普通 IP:Port 与 VLESS UDS）。
// excludeInboundID > 0 时排除自身（更新路径）。返回归一化后的 listen / port 与中文错误消息。
func (d *Deps) validateInboundListenAndPort(serverID, excludeInboundID uint64, protocol, listen string, port int, streamSettings string) (string, int, string) {
	normListen := strings.TrimSpace(listen)
	if models.IsUDSListen(normListen) {
		if protocol != models.ProtocolVless {
			return "", 0, "Unix Domain Socket 监听仅支持 VLESS 入站"
		}
		if err := models.ValidateUDSListen(normListen); err != nil {
			return "", 0, err.Error()
		}
		if err := xray.ValidateUDSInboundStream(normListen, streamSettings); err != nil {
			return "", 0, err.Error()
		}
		// 同服务器 UDS 路径判重（剥离 ",perm" 并 path.Clean，如 /dev/shm/a.sock 与 /dev/shm/a.sock,0666 判重）
		wantKey := models.NormalizeUDSListen(normListen)
		q := d.DB.Model(&models.Inbound{}).Select("id, listen").
			Where("server_id = ? AND (listen LIKE '/%' OR listen LIKE '@%')", serverID)
		if excludeInboundID > 0 {
			q = q.Where("id != ?", excludeInboundID)
		}
		var existing []models.Inbound
		if err := q.Find(&existing).Error; err == nil {
			for _, item := range existing {
				if models.NormalizeUDSListen(item.Listen) == wantKey {
					return "", 0, "该服务器上已存在相同路径的 Unix Domain Socket 监听"
				}
			}
		}
		return normListen, 0, ""
	}

	if port < 1 || port > 65535 {
		return "", 0, "端口需在 1-65535 之间"
	}
	q := d.DB.Model(&models.Inbound{}).Where("server_id = ? AND port = ?", serverID, port)
	if excludeInboundID > 0 {
		q = q.Where("id != ?", excludeInboundID)
	}
	var cnt int64
	q.Count(&cnt)
	if cnt > 0 {
		return "", 0, "该服务器上端口已被占用"
	}
	return normListen, port, ""
}

// pushFail 配置生成/待推送失败时向客户端上抛（U19：不再静默打日志返回成功——
// 变更已入库但节点侧未生效，必须让管理员知道并处理）。
func pushFail(c *gin.Context, serverID uint64, err error) {
	log.Printf("config push failed (server=%d): %v", serverID, err)
	util.ServerError(c, "变更已保存，但配置生成失败: "+err.Error())
}

// parseOptionalCertID 解析入站更新请求中的 cert_id 三元语义：
// 缺省 → (false, nil, nil)；null 或 0 → (true, nil, nil)；正整数 → (true, &id, nil)。
func parseOptionalCertID(raw json.RawMessage) (bool, *uint64, error) {
	if len(raw) == 0 {
		return false, nil, nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return true, nil, nil
	}
	var id uint64
	if err := json.Unmarshal(raw, &id); err != nil {
		return true, nil, fmt.Errorf("无效的证书 ID")
	}
	if id == 0 {
		return true, nil, nil
	}
	return true, &id, nil
}

// enqueueConfig 入站变更后自动生成配置并待推送。
// 若节点已处于 pushed 同步态、新生成字节与主控记录的已应用内容完全一致且无磁盘偏离，
// 说明本次修改未影响该服务器的服务端配置（如仅修改客户端字段），跳过无意义的保存与冷推重启。
func (d *Deps) enqueueConfig(serverID uint64) error {
	if d.Config == nil || d.Hub == nil {
		return nil
	}
	cfg, err := d.Config.Generate(serverID)
	if err != nil {
		return fmt.Errorf("生成配置失败: %w", err)
	}
	if p, perr := d.Config.GetPending(serverID); perr == nil && p != nil && p.Status == "pushed" {
		applied := d.Config.AppliedConfig(serverID)
		if applied != "" && applied == cfg {
			drifted := false
			if d.DB != nil && p.AppliedHash != "" {
				var srv models.Server
				if serr := d.DB.Select("xray_disk_hash").First(&srv, serverID).Error; serr == nil &&
					srv.XrayDiskHash != "" && srv.XrayDiskHash != p.AppliedHash {
					drifted = true
				}
			}
			if !drifted {
				return nil
			}
		}
	}
	if err := d.Config.SavePending(serverID, cfg); err != nil {
		return fmt.Errorf("保存待推送配置失败: %w", err)
	}
	go d.Hub.PushPending(serverID)
	return nil
}

// renameInboundTagInRules 在入站改名时同步替换本服路由规则里（含逗号/JSON 数组多标签）对旧 tag 的引用。
func (d *Deps) renameInboundTagInRules(serverID uint64, oldTag, newTag string) {
	var rules []models.ServerRoutingRule
	if err := d.DB.Where("server_id = ? AND inbound_tag != ''", serverID).Find(&rules).Error; err != nil {
		return
	}
	for i := range rules {
		r := &rules[i]
		tags := xray.ParseStringList(r.InboundTag)
		changed := false
		for j, t := range tags {
			if t == oldTag {
				tags[j] = newTag
				changed = true
			}
		}
		if !changed {
			continue
		}
		trimmed := strings.TrimSpace(r.InboundTag)
		var next string
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if b, err := json.Marshal(tags); err == nil {
				next = string(b)
			}
		}
		if next == "" {
			next = strings.Join(tags, ",")
		}
		_ = d.DB.Model(r).Update("inbound_tag", next).Error
	}
}
