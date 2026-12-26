package api

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// accessPointForm 用户接入点请求体（订阅与客户端对外配置的唯一真源）。
type accessPointForm struct {
	Name               string                       `json:"name" binding:"required,max=128"`
	CustomHost         string                       `json:"custom_host" binding:"max=255"`
	CustomPort         int                          `json:"custom_port"`
	IPVersion          string                       `json:"ip_version"`
	ClientTLS          *models.AccessPointClientTLS `json:"client_tls"`
	TargetType         string                       `json:"target_type"` // "inbound" | ""
	TargetInboundID    *uint64                      `json:"target_inbound_id"`
	Enabled            *bool                        `json:"enabled"`
	Remark             string                       `json:"remark" binding:"max=255"`
	PermissionGroupIDs []uint64                     `json:"permission_group_ids"`
}

// AccessPointView 用户接入点对外结构（带动态计算的已消费端点与安全层数据）。
type AccessPointView struct {
	models.UserAccessPoint
	ClientTLS           *models.AccessPointClientTLS `json:"client_tls,omitempty"`
	PermissionGroupIDs  []uint64                     `json:"permission_group_ids"`
	TargetServerName    string                       `json:"target_server_name,omitempty"`
	TargetInboundTag    string                       `json:"target_inbound_tag,omitempty"`
	TargetInboundIsUDS  bool                         `json:"target_inbound_is_uds,omitempty"`
	TargetInboundListen string                       `json:"target_inbound_listen,omitempty"`
	ResolvedHost        string                       `json:"resolved_host,omitempty"`
	ResolvedPort        int                          `json:"resolved_port,omitempty"`
	ResolvedProtocol    string                       `json:"resolved_protocol,omitempty"`
	ResolvedSecurity    string                       `json:"resolved_security,omitempty"`
	ResolvedALPN        []string                     `json:"resolved_alpn,omitempty"`
	ResolvedTargetDesc  string                       `json:"resolved_target_desc,omitempty"`
	IsTunnel            bool                         `json:"is_tunnel,omitempty"`
	TunnelLandingDesc   string                       `json:"tunnel_landing_desc,omitempty"`
}

// resolveLandingInboundMap 沿四层直通（tunnel）防环追踪到最终落地入站。
func resolveLandingInboundMap(inb models.Inbound, inbMap map[uint64]models.Inbound) (models.Inbound, bool) {
	cur := inb
	visited := map[uint64]bool{}
	for cur.Type == models.InboundTypeTunnel || (cur.Type == models.InboundTypeForward && cur.Protocol == models.ProtocolTunnel) {
		visited[cur.ID] = true
		if cur.TargetInboundID == nil || *cur.TargetInboundID == 0 {
			return models.Inbound{}, false
		}
		next, ok := inbMap[*cur.TargetInboundID]
		if !ok || visited[next.ID] {
			return models.Inbound{}, false
		}
		cur = next
	}
	return cur, true
}

// resolveAPSecuritySummary 按落地入站与接入点客户端 TLS 覆写计算展示用的生效安全层与 ALPN。
func resolveAPSecuritySummary(landing *models.Inbound, clientTLS *models.AccessPointClientTLS) (string, []string) {
	if landing == nil {
		return "", nil
	}
	switch landing.Protocol {
	case models.ProtocolHysteria:
		return "tls", []string{"h3"}
	case models.ProtocolVless:
		spec := contracts.DecodeInbound(landing)
		sec := spec.Security
		if sec == "" {
			sec = "none"
		}
		if sec == "reality" {
			return "reality", nil
		}
		if clientTLS != nil && (clientTLS.Security == "tls" || clientTLS.Security == "none") {
			sec = clientTLS.Security
		}
		if sec != "tls" {
			return sec, nil
		}
		if clientTLS != nil && len(clientTLS.ALPN) > 0 {
			return "tls", append([]string(nil), clientTLS.ALPN...)
		}
		if spec.Security == "tls" && spec.TLS != nil && len(spec.TLS.ALPN) > 0 {
			return "tls", append([]string(nil), spec.TLS.ALPN...)
		}
		if spec.Network == "xhttp" {
			return "tls", []string{"h2"}
		}
		return "tls", nil
	default:
		return "", nil
	}
}

func buildAccessPointView(
	ap models.UserAccessPoint,
	gids []uint64,
	srvMap map[uint64]models.Server,
	inbMap map[uint64]models.Inbound,
) AccessPointView {
	if gids == nil {
		gids = []uint64{}
	}
	clientTLS := ap.DecodeClientTLS()
	v := AccessPointView{
		UserAccessPoint:    ap,
		ClientTLS:          clientTLS,
		PermissionGroupIDs: gids,
	}

	if ap.TargetType == "inbound" && ap.TargetInboundID != nil && *ap.TargetInboundID > 0 {
		if inb, ok := inbMap[*ap.TargetInboundID]; ok {
			v.TargetInboundTag = inb.Tag
			v.TargetInboundIsUDS = inb.IsUDS()
			v.TargetInboundListen = inb.Listen
			srv := srvMap[inb.ServerID]
			v.TargetServerName = srv.Name
			v.ResolvedProtocol = inb.Protocol
			if ap.CustomHost != "" {
				v.ResolvedHost = ap.CustomHost
			} else {
				v.ResolvedHost = srv.Host
			}
			if ap.CustomPort > 0 {
				v.ResolvedPort = ap.CustomPort
			} else {
				v.ResolvedPort = inb.Port
			}
			v.ResolvedTargetDesc = fmt.Sprintf("%s ｜ %s", srv.Name, inb.Tag)

			if inb.Type == models.InboundTypeTunnel || (inb.Type == models.InboundTypeForward && inb.Protocol == models.ProtocolTunnel) {
				v.IsTunnel = true
				if inb.TargetInboundID != nil && *inb.TargetInboundID > 0 {
					if tgtInb, ok := inbMap[*inb.TargetInboundID]; ok {
						tgtSrv := srvMap[tgtInb.ServerID]
						v.TunnelLandingDesc = fmt.Sprintf("%s (%s:%d)", tgtSrv.Name, tgtInb.Tag, tgtInb.Port)
						v.ResolvedTargetDesc = fmt.Sprintf("直通 %s:%d → %s (%s)", srv.Name, inb.Port, tgtSrv.Name, tgtInb.Tag)
					}
				} else if inb.TargetAddress != "" && inb.TargetPort > 0 {
					v.TunnelLandingDesc = fmt.Sprintf("%s:%d", inb.TargetAddress, inb.TargetPort)
					v.ResolvedTargetDesc = fmt.Sprintf("直通 %s:%d → %s:%d", srv.Name, inb.Port, inb.TargetAddress, inb.TargetPort)
				} else {
					v.TunnelLandingDesc = "未绑定"
					v.ResolvedTargetDesc = fmt.Sprintf("直通 %s:%d (未绑定)", srv.Name, inb.Port)
				}
			}

			if landing, ok := resolveLandingInboundMap(inb, inbMap); ok {
				v.ResolvedSecurity, v.ResolvedALPN = resolveAPSecuritySummary(&landing, clientTLS)
			}
		}
	}

	return v
}

func (d *Deps) fetchTopologyContext() (map[uint64]models.Server, map[uint64]models.Inbound) {
	var servers []models.Server
	_ = d.DB.Find(&servers).Error
	srvMap := make(map[uint64]models.Server)
	for _, s := range servers {
		srvMap[s.ID] = s
	}
	var inbounds []models.Inbound
	_ = d.DB.Find(&inbounds).Error
	inbMap := make(map[uint64]models.Inbound)
	for _, inb := range inbounds {
		inbMap[inb.ID] = inb
	}
	return srvMap, inbMap
}

// validateAccessPointTarget 校验接入点目标绑定合法性（目标类型白名单 + 引用实体存在且类型正确），
// 返回绑定的首跳入站（未绑定目标时返回 nil, true）。
func (d *Deps) validateAccessPointTarget(c *gin.Context, targetType string, inboundID *uint64) (*models.Inbound, bool) {
	switch targetType {
	case "":
		return nil, true
	case "inbound":
		if inboundID == nil || *inboundID == 0 {
			util.BadRequest(c, "直连模式需指定目标入站")
			return nil, false
		}
		var inb models.Inbound
		if err := d.DB.First(&inb, *inboundID).Error; err != nil {
			util.BadRequest(c, "目标入站不存在")
			return nil, false
		}
		if !inb.CanServeAccessPoint() {
			util.BadRequest(c, "接入点只能连接具备对外接入属性的入站（不能连接内部中转链路）")
			return nil, false
		}
		if inb.IsTunnel() && (inb.TargetInboundID == nil || *inb.TargetInboundID == 0) && (inb.TargetAddress == "" || inb.TargetPort == 0) {
			util.BadRequest(c, "该四层直通入站尚未配置落地目标，请先完成连线或填写目标地址")
			return nil, false
		}
		return &inb, true
	default:
		util.BadRequest(c, "目标类型仅支持 inbound")
		return nil, false
	}
}

// resolveLandingInboundDB 在 DB 中沿 tunnel 防环追踪到落地入站。
func (d *Deps) resolveLandingInboundDB(firstHop *models.Inbound) *models.Inbound {
	if firstHop == nil {
		return nil
	}
	cur := *firstHop
	visited := map[uint64]bool{}
	for cur.Type == models.InboundTypeTunnel || (cur.Type == models.InboundTypeForward && cur.Protocol == models.ProtocolTunnel) {
		visited[cur.ID] = true
		if cur.TargetInboundID == nil || *cur.TargetInboundID == 0 {
			return nil
		}
		var next models.Inbound
		if err := d.DB.First(&next, *cur.TargetInboundID).Error; err != nil || visited[next.ID] {
			return nil
		}
		cur = next
	}
	return &cur
}

// validateAndNormalizeAPClientTLS 按目标落地入站协议校验并归一化接入点客户端 TLS 配置。
func validateAndNormalizeAPClientTLS(c *gin.Context, landing *models.Inbound, raw *models.AccessPointClientTLS) (*models.AccessPointClientTLS, bool) {
	if raw == nil {
		return nil, true
	}
	cfg := *raw
	if len(raw.ALPN) > 0 {
		cfg.ALPN = append([]string(nil), raw.ALPN...)
	}
	cfg.Normalize()

	switch cfg.Security {
	case "", "tls", "none":
	default:
		util.BadRequest(c, "客户端安全层模式仅支持继承入站、tls 或 none")
		return nil, false
	}
	switch cfg.CertVerifyMode {
	case models.CertVerifyInherit, models.CertVerifySystem, models.CertVerifyInboundPin, models.CertVerifyCustomPin, models.CertVerifyInsecure:
	default:
		util.BadRequest(c, "证书校验模式无效（支持继承入站、system、inbound_pin、custom_pin、insecure）")
		return nil, false
	}
	if cfg.CertVerifyMode == models.CertVerifyCustomPin && cfg.PinnedPeerCertSha256 == "" {
		util.BadRequest(c, "自定义指纹固定模式下必须填写证书 SHA-256 指纹")
		return nil, false
	}
	if len(cfg.ALPN) > 8 {
		util.BadRequest(c, "ALPN 协议数量不能超过 8 项")
		return nil, false
	}
	for _, a := range cfg.ALPN {
		if len(a) > 32 || strings.ContainsAny(a, " \t\r\n,") {
			util.BadRequest(c, "ALPN 协议名格式无效（不可包含空白或逗号，单项最长 32 字符）")
			return nil, false
		}
	}
	if cfg.ECHEnabled && strings.ContainsAny(cfg.ECHConfig, " \t\r\n") {
		util.BadRequest(c, "ECH Config 不能包含空白或换行字符")
		return nil, false
	}
	if cfg.ECHEnabled && strings.ContainsAny(cfg.ECHQueryServerName, " \t\r\n") {
		util.BadRequest(c, "ECH 查询域名不能包含空白字符")
		return nil, false
	}

	if landing != nil {
		switch landing.Protocol {
		case models.ProtocolVless:
			spec := contracts.DecodeInbound(landing)
			if spec.Security == "reality" {
				if cfg.Security == "tls" || cfg.Security == "none" {
					util.BadRequest(c, "目标入站使用 REALITY 安全层，接入点不支持覆盖为 TLS 或明文")
					return nil, false
				}
				return nil, true
			}
			if cfg.Security == "none" {
				// 显式选择明文时清理仅 TLS 生效的子字段，避免库内残留歧义配置
				cfg = models.AccessPointClientTLS{Security: "none"}
			}
		case models.ProtocolHysteria:
			if cfg.Security != "" && cfg.Security != "tls" {
				util.BadRequest(c, "Hysteria 2 固定使用 TLS + h3，不支持修改安全层模式")
				return nil, false
			}
			// Hysteria 2 开放 SNI 与证书校验（模式 / Pin / 按名验签 / 跳过校验）覆写
			cfg = models.AccessPointClientTLS{
				SNI:                  cfg.SNI,
				CertVerifyMode:       cfg.CertVerifyMode,
				AllowInsecure:        cfg.AllowInsecure,
				PinnedPeerCertSha256: cfg.PinnedPeerCertSha256,
				VerifyPeerCertByName: cfg.VerifyPeerCertByName,
			}
		}
	} else if cfg.Security == "none" {
		cfg = models.AccessPointClientTLS{Security: "none"}
	}

	if cfg.IsZero() {
		return nil, true
	}
	return &cfg, true
}

// AdminGetAccessPoints GET /api/v1/admin/access-points —— 查询所有用户接入点
func (d *Deps) AdminGetAccessPoints(c *gin.Context) {
	var list []models.UserAccessPoint
	if err := d.DB.Order("id ASC").Find(&list).Error; err != nil {
		util.ServerError(c, "查询接入点列表失败")
		return
	}
	ids := make([]uint64, 0, len(list))
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	groupMap := services.BatchAccessPointPermissionGroupIDs(d.DB, ids)
	srvMap, inbMap := d.fetchTopologyContext()

	views := make([]AccessPointView, 0, len(list))
	for i := range list {
		ap := list[i]
		views = append(views, buildAccessPointView(ap, groupMap[ap.ID], srvMap, inbMap))
	}
	util.OK(c, gin.H{"items": views})
}

// AdminCreateAccessPoint POST /api/v1/admin/access-points —— 创建用户接入点
func (d *Deps) AdminCreateAccessPoint(c *gin.Context) {
	var req accessPointForm
	if !util.BindJSON(c, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		util.BadRequest(c, "接入点名称不能为空")
		return
	}
	if req.CustomPort < 0 || req.CustomPort > 65535 {
		util.BadRequest(c, "自定义连接端口需在 0-65535 之间")
		return
	}
	normIPVersion, ok := models.NormalizeIPVersion(req.IPVersion)
	if !ok {
		util.BadRequest(c, "IP 版本取值无效，仅支持留空、dual、ipv4、ipv6、ipv4-prefer、ipv6-prefer")
		return
	}
	firstHop, ok := d.validateAccessPointTarget(c, req.TargetType, req.TargetInboundID)
	if !ok {
		return
	}
	if firstHop != nil && firstHop.IsUDS() && req.CustomPort <= 0 {
		util.BadRequest(c, "目标入站为 Unix Domain Socket 监听，请在接入点填写对外连接端口")
		return
	}
	landing := d.resolveLandingInboundDB(firstHop)
	normTLS, ok := validateAndNormalizeAPClientTLS(c, landing, req.ClientTLS)
	if !ok {
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	ap := models.UserAccessPoint{
		Name:            name,
		CustomHost:      strings.TrimSpace(req.CustomHost),
		CustomPort:      req.CustomPort,
		IPVersion:       normIPVersion,
		ClientTLSJSON:   models.EncodeClientTLS(normTLS),
		TargetType:      req.TargetType,
		TargetInboundID: req.TargetInboundID,
		Enabled:         enabled,
		Remark:          req.Remark,
	}

	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&ap).Error; err != nil {
			return err
		}
		if req.PermissionGroupIDs != nil {
			return services.SyncAccessPointPermissionGroups(tx, ap.ID, req.PermissionGroupIDs)
		}
		return nil
	}); err != nil {
		util.ServerError(c, "创建接入点失败")
		return
	}

	d.TriggerUserChange()

	srvMap, inbMap := d.fetchTopologyContext()
	util.OK(c, gin.H{
		"access_point": buildAccessPointView(ap, req.PermissionGroupIDs, srvMap, inbMap),
	})
}

// AdminUpdateAccessPoint PUT /api/v1/admin/access-points/:id —— 更新用户接入点
func (d *Deps) AdminUpdateAccessPoint(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的接入点 ID")
		return
	}
	var ap models.UserAccessPoint
	if err := d.DB.First(&ap, id).Error; err != nil {
		util.Fail(c, 404, "接入点不存在")
		return
	}

	var req struct {
		Name               string          `json:"name" binding:"required,max=128"`
		CustomHost         string          `json:"custom_host" binding:"max=255"`
		CustomPort         int             `json:"custom_port"`
		IPVersion          *string         `json:"ip_version"` // 缺省=保留原值 / ""=清空 / 合法枚举=覆盖
		ClientTLS          json.RawMessage `json:"client_tls"` // 三态：缺省=保留原值 / null或{}=清空 / 对象=覆盖
		TargetType         string          `json:"target_type"`
		TargetInboundID    *uint64         `json:"target_inbound_id"`
		Enabled            *bool           `json:"enabled"`
		Remark             string          `json:"remark" binding:"max=255"`
		PermissionGroupIDs []uint64        `json:"permission_group_ids"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	if req.CustomPort < 0 || req.CustomPort > 65535 {
		util.BadRequest(c, "自定义连接端口需在 0-65535 之间")
		return
	}
	firstHop, ok := d.validateAccessPointTarget(c, req.TargetType, req.TargetInboundID)
	if !ok {
		return
	}
	if firstHop != nil && firstHop.IsUDS() && req.CustomPort <= 0 {
		util.BadRequest(c, "目标入站为 Unix Domain Socket 监听，请在接入点填写对外连接端口")
		return
	}
	landing := d.resolveLandingInboundDB(firstHop)
	var rawTLS *models.AccessPointClientTLS
	if len(req.ClientTLS) == 0 {
		// 字段未传（如行内快捷 toggle enabled）：保留已有客户端 TLS 配置
		rawTLS = ap.DecodeClientTLS()
	} else if trimmed := strings.TrimSpace(string(req.ClientTLS)); trimmed != "null" && trimmed != "{}" {
		var parsed models.AccessPointClientTLS
		if err := json.Unmarshal(req.ClientTLS, &parsed); err != nil {
			util.BadRequest(c, "客户端 TLS 配置格式无效")
			return
		}
		rawTLS = &parsed
	}
	normTLS, ok := validateAndNormalizeAPClientTLS(c, landing, rawTLS)
	if !ok {
		return
	}

	origEnabled := ap.Enabled
	origTargetType := ap.TargetType
	var origTargetInboundID uint64
	if ap.TargetInboundID != nil {
		origTargetInboundID = *ap.TargetInboundID
	}
	var origGroupIDs []uint64
	if req.PermissionGroupIDs != nil {
		origGroupIDs = services.AccessPointPermissionGroupIDs(d.DB, ap.ID)
	}

	updates := map[string]any{}
	if req.Name != "" {
		updates["name"] = strings.TrimSpace(req.Name)
	}
	updates["custom_host"] = strings.TrimSpace(req.CustomHost)
	updates["custom_port"] = req.CustomPort
	if req.IPVersion != nil {
		normIPVersion, ok := models.NormalizeIPVersion(*req.IPVersion)
		if !ok {
			util.BadRequest(c, "IP 版本取值无效，仅支持留空、dual、ipv4、ipv6、ipv4-prefer、ipv6-prefer")
			return
		}
		updates["ip_version"] = normIPVersion
	}
	updates["client_tls_json"] = models.EncodeClientTLS(normTLS)
	updates["target_type"] = req.TargetType
	updates["target_inbound_id"] = req.TargetInboundID
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	updates["remark"] = req.Remark

	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		if len(updates) > 0 {
			if err := tx.Model(&ap).Updates(updates).Error; err != nil {
				return err
			}
		}
		if req.PermissionGroupIDs != nil {
			return services.SyncAccessPointPermissionGroups(tx, ap.ID, req.PermissionGroupIDs)
		}
		return nil
	}); err != nil {
		util.ServerError(c, "更新接入点失败")
		return
	}

	// 仅在影响节点用户访问范围的字段（启停/目标类型/目标入站/权限组）真正变化时才广播热更；
	// 只改名称、自定义连接地址/端口、client_tls 或备注仅影响用户订阅展示，不触碰服务端。
	newEnabled := origEnabled
	if req.Enabled != nil {
		newEnabled = *req.Enabled
	}
	var newTargetInboundID uint64
	if req.TargetInboundID != nil {
		newTargetInboundID = *req.TargetInboundID
	}
	groupsChanged := req.PermissionGroupIDs != nil && !sameUint64Set(origGroupIDs, req.PermissionGroupIDs)
	if newEnabled != origEnabled || req.TargetType != origTargetType || newTargetInboundID != origTargetInboundID || groupsChanged {
		d.TriggerUserChange()
	}

	d.DB.First(&ap, id)
	gids := services.AccessPointPermissionGroupIDs(d.DB, id)
	srvMap, inbMap := d.fetchTopologyContext()
	util.OK(c, gin.H{
		"access_point": buildAccessPointView(ap, gids, srvMap, inbMap),
	})
}

// AdminSetAccessPointTarget PUT /api/v1/admin/access-points/:id/target —— 快捷连线/解绑目标
func (d *Deps) AdminSetAccessPointTarget(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的接入点 ID")
		return
	}
	var ap models.UserAccessPoint
	if err := d.DB.First(&ap, id).Error; err != nil {
		util.Fail(c, 404, "接入点不存在")
		return
	}

	var req struct {
		TargetType      string  `json:"target_type"` // "inbound" | ""
		TargetInboundID *uint64 `json:"target_inbound_id"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	firstHop, ok := d.validateAccessPointTarget(c, req.TargetType, req.TargetInboundID)
	if !ok {
		return
	}
	if firstHop != nil && firstHop.IsUDS() && ap.CustomPort <= 0 {
		util.BadRequest(c, "目标入站为 Unix Domain Socket 监听，请先在接入点设置中填写对外连接端口后再连线")
		return
	}
	landing := d.resolveLandingInboundDB(firstHop)
	normTLS, ok := validateAndNormalizeAPClientTLS(c, landing, ap.DecodeClientTLS())
	if !ok {
		return
	}

	updates := map[string]any{
		"target_type":       req.TargetType,
		"target_inbound_id": req.TargetInboundID,
		"client_tls_json":   models.EncodeClientTLS(normTLS),
	}
	if err := d.DB.Model(&ap).Updates(updates).Error; err != nil {
		util.ServerError(c, "更新目标失败")
		return
	}

	d.TriggerUserChange()

	d.DB.First(&ap, id)
	gids := services.AccessPointPermissionGroupIDs(d.DB, id)
	srvMap, inbMap := d.fetchTopologyContext()
	util.OK(c, gin.H{
		"access_point": buildAccessPointView(ap, gids, srvMap, inbMap),
	})
}

// AdminDeleteAccessPoint DELETE /api/v1/admin/access-points/:id —— 删除用户接入点
func (d *Deps) AdminDeleteAccessPoint(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的接入点 ID")
		return
	}
	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		_ = tx.Where("access_point_id = ?", id).Delete(&models.PermissionGroupAccessPoint{}).Error
		return tx.Delete(&models.UserAccessPoint{}, id).Error
	}); err != nil {
		util.ServerError(c, "删除接入点失败")
		return
	}
	d.TriggerUserChange()
	util.OK(c, gin.H{"deleted": id})
}

func sameUint64Set(a, b []uint64) bool {
	sa := make(map[uint64]struct{}, len(a))
	for _, v := range a {
		sa[v] = struct{}{}
	}
	sb := make(map[uint64]struct{}, len(b))
	for _, v := range b {
		sb[v] = struct{}{}
	}
	if len(sa) != len(sb) {
		return false
	}
	for k := range sa {
		if _, ok := sb[k]; !ok {
			return false
		}
	}
	return true
}
