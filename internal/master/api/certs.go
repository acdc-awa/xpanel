package api

import (
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel-node/pkg/tlscert"
	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/nodegate"
	"github.com/acdc-awa/xpanel/internal/master/xray"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/certutil"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// managedCertPathRe 匹配配置中托管服务端证书的固定落盘路径（与 xray.certFilePath / contracts.CertStorageKey 同源）。
var managedCertPathRe = regexp.MustCompile(`/etc/xray/certs/cert-(\d+)/`)

// certRefView 证书被引用位置（入站所在服务器 + 入站标签）。
type certRefView struct {
	ServerID   uint64 `json:"server_id"`
	ServerName string `json:"server_name"`
	InboundID  uint64 `json:"inbound_id"`
	InboundTag string `json:"inbound_tag"`
}

// certChainItemView 证书链中的上级 CA 简要信息。
type certChainItemView struct {
	CommonName   string `json:"common_name"`
	Organization string `json:"organization,omitempty"`
	IssuerCN     string `json:"issuer_cn,omitempty"`
	KeyType      string `json:"key_type,omitempty"`
	NotBefore    string `json:"not_before,omitempty"`
	NotAfter     string `json:"not_after,omitempty"`
	IsCA         bool   `json:"is_ca"`
}

// certView 证书对外结构（私钥 KeyPEM 永不回传；CertPEM 为公钥证书链，允许查看与导出）。
type certView struct {
	ID                 uint64              `json:"id"`
	Domain             string              `json:"domain"`
	CommonName         string              `json:"common_name,omitempty"`
	SANDNS             []string            `json:"san_dns,omitempty"`
	SANIP              []string            `json:"san_ip,omitempty"`
	CertPEM            string              `json:"cert_pem,omitempty"`
	NotBefore          string              `json:"not_before,omitempty"`
	NotAfter           string              `json:"not_after"`
	PinSHA256          string              `json:"pin_sha256"`  // leaf DER SHA-256（hex），链式代理自动 pin
	SelfSigned         bool                `json:"self_signed"` // 面板一键生成的自签证书
	CAID               *uint64             `json:"ca_id,omitempty"`
	CAName             string              `json:"ca_name,omitempty"`
	KeyType            string              `json:"key_type,omitempty"`
	SignatureAlgorithm string              `json:"signature_algorithm,omitempty"`
	SerialNumber       string              `json:"serial_number,omitempty"`
	IssuerCN           string              `json:"issuer_cn,omitempty"`
	IssuerO            string              `json:"issuer_o,omitempty"`
	Chain              []certChainItemView `json:"chain,omitempty"`
	Remark             string              `json:"remark"`
	Refs               []certRefView       `json:"refs"` // 引用该证书的入站（服务器/标签）
	CreatedAt          string              `json:"created_at"`
}

func toCertView(c *models.Cert) certView {
	v := certView{
		ID:         c.ID,
		Domain:     c.Domain,
		CertPEM:    c.CertPEM,
		NotAfter:   c.NotAfter.Format("2006-01-02 15:04"),
		PinSHA256:  c.PinSHA256,
		SelfSigned: c.SelfSigned,
		CAID:       c.CAID,
		KeyType:    c.KeyType,
		Remark:     c.Remark,
		CreatedAt:  c.CreatedAt.Format("2006-01-02 15:04"),
	}
	if details, err := certutil.InspectCertChain(c.CertPEM); err == nil && details != nil {
		v.CommonName = details.CommonName
		v.SANDNS = details.SANDNS
		v.SANIP = details.SANIP
		v.SignatureAlgorithm = details.SignatureAlgorithm
		v.SerialNumber = details.SerialNumber
		v.IssuerCN = details.IssuerCN
		v.IssuerO = details.IssuerO
		if !details.NotBefore.IsZero() {
			v.NotBefore = details.NotBefore.Format("2006-01-02 15:04")
		}
		if v.KeyType == "" {
			v.KeyType = details.KeyType
		}
		if len(details.Chain) > 0 {
			v.Chain = make([]certChainItemView, 0, len(details.Chain))
			for _, item := range details.Chain {
				v.Chain = append(v.Chain, certChainItemView{
					CommonName:   item.CommonName,
					Organization: item.Organization,
					IssuerCN:     item.IssuerCN,
					KeyType:      item.KeyType,
					NotBefore:    item.NotBefore.Format("2006-01-02 15:04"),
					NotAfter:     item.NotAfter.Format("2006-01-02 15:04"),
					IsCA:         item.IsCA,
				})
			}
		}
	}
	return v
}

// certForm 证书创建表单（Domain 选填：留空时自动从叶子证书 CN/SAN 提取）。
type certForm struct {
	Domain  string `json:"domain" binding:"max=128"`
	CertPEM string `json:"cert_pem" binding:"required"`
	KeyPEM  string `json:"key_pem" binding:"required"`
	Remark  string `json:"remark"`
}

// AdminCerts GET /api/v1/admin/certs —— 证书列表（不含 PEM，附带引用位置）。
func (d *Deps) AdminCerts(c *gin.Context) {
	var list []models.Cert
	if err := d.DB.Order("id DESC").Find(&list).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	// 引用聚合：cert_id → 实际启用 TLS 的引用入站（服务器名）
	refMap := map[uint64][]certRefView{}
	var inbounds []models.Inbound
	if err := d.DB.Where("cert_id IS NOT NULL AND cert_id > 0").Find(&inbounds).Error; err == nil && len(inbounds) > 0 {
		active := make([]models.Inbound, 0, len(inbounds))
		for _, inb := range inbounds {
			if inb.CertID == nil || *inb.CertID == 0 {
				continue
			}
			if !xray.InboundUsesTLS(inb.Protocol, inb.Type, inb.StreamSettings) {
				continue
			}
			active = append(active, inb)
		}
		serverIDs := make([]uint64, 0, len(active))
		seenSrv := map[uint64]bool{}
		for _, inb := range active {
			if !seenSrv[inb.ServerID] {
				seenSrv[inb.ServerID] = true
				serverIDs = append(serverIDs, inb.ServerID)
			}
		}
		srvName := map[uint64]string{}
		if len(serverIDs) > 0 {
			var servers []models.Server
			if err := d.DB.Select("id", "name").Where("id IN ?", serverIDs).Find(&servers).Error; err == nil {
				for _, s := range servers {
					srvName[s.ID] = s.Name
				}
			}
		}
		for _, inb := range active {
			refMap[*inb.CertID] = append(refMap[*inb.CertID], certRefView{
				ServerID: inb.ServerID, ServerName: srvName[inb.ServerID],
				InboundID: inb.ID, InboundTag: inb.Tag,
			})
		}
	}
	// 汇总所有关联的 CA 名称
	caIDs := make([]uint64, 0)
	for _, c := range list {
		if c.CAID != nil && *c.CAID != 0 {
			caIDs = append(caIDs, *c.CAID)
		}
	}
	caNames := map[uint64]string{}
	if len(caIDs) > 0 {
		var cas []models.CACert
		if err := d.DB.Select("id", "name").Where("id IN ?", caIDs).Find(&cas).Error; err == nil {
			for _, ca := range cas {
				caNames[ca.ID] = ca.Name
			}
		}
	}

	items := make([]certView, 0, len(list))
	for i := range list {
		v := toCertView(&list[i])
		v.Refs = refMap[list[i].ID]
		if list[i].CAID != nil {
			v.CAName = caNames[*list[i].CAID]
		}
		items = append(items, v)
	}
	util.OK(c, gin.H{"items": items})
}

// AdminCreateCert POST /api/v1/admin/certs —— 上传证书：校验 PEM 匹配 + 自动提取 CN/SAN 与算法，
// 保存后推送到引用该证书的节点（push_cert）。
func (d *Deps) AdminCreateCert(c *gin.Context) {
	var req certForm
	if !util.BindJSON(c, &req) {
		return
	}
	certPEM := strings.TrimSpace(req.CertPEM)
	keyPEM := strings.TrimSpace(req.KeyPEM)

	domain := strings.TrimSpace(req.Domain)
	if domain == "" {
		extracted, err := certutil.ExtractPrimaryDomain(certPEM)
		if err != nil {
			util.BadRequest(c, err.Error())
			return
		}
		domain = extracted
	}
	if !tlscert.DomainRe.MatchString(domain) || strings.Contains(domain, "..") {
		util.BadRequest(c, "域名格式无效（仅允许字母数字 . - 及前导 *.）")
		return
	}
	notAfter, err := tlscert.NotAfter(certPEM)
	if err != nil {
		util.BadRequest(c, "证书解析失败: "+err.Error())
		return
	}
	if err := tlscert.ValidatePair(certPEM, keyPEM); err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	if err := certutil.ValidateServerCert(certPEM, domain); err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	pin, err := tlscert.PinSHA256Hex(certPEM)
	if err != nil {
		util.BadRequest(c, "pin 计算失败: "+err.Error())
		return
	}
	keyType := ""
	if details, err := certutil.InspectCertChain(certPEM); err == nil && details != nil {
		keyType = details.KeyType
	}
	cert := models.Cert{
		Domain: domain, CertPEM: certPEM, KeyPEM: keyPEM,
		NotAfter: notAfter, PinSHA256: pin, KeyType: keyType, Remark: strings.TrimSpace(req.Remark),
	}
	if err := d.DB.Create(&cert).Error; err != nil {
		util.ServerError(c, "创建失败")
		return
	}
	d.pushCertToUsers(&cert)
	util.OK(c, gin.H{"cert": toCertView(&cert)})
}

// AdminGenerateSelfSignedCert POST /api/v1/admin/certs/self-signed —— 一键生成自签证书（支持高级自定义参数）。
func (d *Deps) AdminGenerateSelfSignedCert(c *gin.Context) {
	var req struct {
		Domain       string   `json:"domain" binding:"required,max=128"`
		SANDNS       []string `json:"san_dns"`
		SANIP        []string `json:"san_ip"`
		Organization string   `json:"organization"`
		Country      string   `json:"country"`
		KeyType      string   `json:"key_type"`
		ValidDays    int      `json:"valid_days"`
		Remark       string   `json:"remark"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	domain := strings.TrimSpace(req.Domain)
	if !tlscert.DomainRe.MatchString(domain) || strings.Contains(domain, "..") {
		util.BadRequest(c, "域名格式无效（仅允许字母数字 . - 及前导 *.）")
		return
	}
	genRes, err := certutil.GenerateCustomSelfSigned(certutil.SelfSignedRequest{
		CommonName:   domain,
		SANDNS:       req.SANDNS,
		SANIP:        req.SANIP,
		Organization: req.Organization,
		Country:      req.Country,
		KeyType:      req.KeyType,
		ValidDays:    req.ValidDays,
	})
	if err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	cert := models.Cert{
		Domain:     domain,
		CertPEM:    genRes.FullchainPEM,
		KeyPEM:     genRes.KeyPEM,
		NotAfter:   genRes.NotAfter,
		PinSHA256:  genRes.PinSHA256,
		SelfSigned: true,
		KeyType:    genRes.KeyType,
		Remark:     req.Remark,
	}
	if err := d.DB.Create(&cert).Error; err != nil {
		util.ServerError(c, "创建失败")
		return
	}
	d.pushCertToUsers(&cert)
	util.OK(c, gin.H{"cert": toCertView(&cert)})
}

// AdminUpdateCert PUT /api/v1/admin/certs/:id —— 仅更新证书备注（证书本身不可变，到期换证请上传/签发新证并切换入站绑定）。
func (d *Deps) AdminUpdateCert(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var cert models.Cert
	if err := d.DB.First(&cert, id).Error; err != nil {
		util.Fail(c, 404, "证书不存在")
		return
	}
	var req struct {
		Remark *string `json:"remark"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	if req.Remark != nil {
		trimmed := strings.TrimSpace(*req.Remark)
		if err := d.DB.Model(&cert).Update("remark", trimmed).Error; err != nil {
			util.ServerError(c, "更新失败")
			return
		}
		cert.Remark = trimmed
	}
	view := toCertView(&cert)
	if cert.CAID != nil {
		var ca models.CACert
		if err := d.DB.First(&ca, *cert.CAID).Error; err == nil {
			view.CAName = ca.Name
		}
	}
	util.OK(c, gin.H{"cert": view})
}

// AdminDeleteCert DELETE /api/v1/admin/certs/:id —— 有生效 TLS 入站引用时拒绝（仅 0 引用可删）。
func (d *Deps) AdminDeleteCert(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var refs []models.Inbound
	if err := d.DB.Where("cert_id = ?", id).Find(&refs).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	for _, inb := range refs {
		if xray.InboundUsesTLS(inb.Protocol, inb.Type, inb.StreamSettings) {
			util.BadRequest(c, "该证书正被入站引用，请先解绑")
			return
		}
	}
	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		// 清理历史非 TLS 入站上残留的 cert_id，避免删证后出现悬空外键。
		if len(refs) > 0 {
			if err := tx.Model(&models.Inbound{}).Where("cert_id = ?", id).Update("cert_id", nil).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("cert_id = ?", id).Delete(&models.PendingCert{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Cert{}, id).Error
	}); err != nil {
		util.ServerError(c, "删除失败")
		return
	}
	util.OK(c, gin.H{"ok": true})
}

// certServerIDs 实际使用某证书（启用 TLS）的服务器（去重）。
func (d *Deps) certServerIDs(certID uint64) []uint64 {
	var inbounds []models.Inbound
	if err := d.DB.Select("server_id", "protocol", "type", "stream_settings").
		Where("cert_id = ?", certID).
		Find(&inbounds).Error; err != nil {
		return nil
	}
	seen := make(map[uint64]bool, len(inbounds))
	out := make([]uint64, 0, len(inbounds))
	for _, inb := range inbounds {
		if seen[inb.ServerID] || !xray.InboundUsesTLS(inb.Protocol, inb.Type, inb.StreamSettings) {
			continue
		}
		seen[inb.ServerID] = true
		out = append(out, inb.ServerID)
	}
	return out
}

// ExtractManagedCertIDs 从生成的 Xray 配置 JSON 中提取所有被引用的托管服务端证书 ID（去重保序）。
func ExtractManagedCertIDs(configJSON string) []uint64 {
	matches := managedCertPathRe.FindAllStringSubmatch(configJSON, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[uint64]bool, len(matches))
	out := make([]uint64, 0, len(matches))
	for _, m := range matches {
		id, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil || id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// EnsureConfigCerts 在发送 MsgPushConfig 前同步把目标配置引用的全部托管服务端证书推到节点并等待落盘回执。
// 任意一张证书下发失败立即返回错误，由 nodegate.PushPending 暂缓本次配置推送。
func (d *Deps) EnsureConfigCerts(serverID uint64, configJSON string) error {
	for _, certID := range ExtractManagedCertIDs(configJSON) {
		if err := d.pushCertToServer(serverID, certID); err != nil {
			return err
		}
	}
	return nil
}

// markPendingCert 记录「该服务器还欠这张证书」；复合唯一键 (server_id, cert_id) 保证幂等。
func (d *Deps) markPendingCert(serverID, certID uint64) {
	pc := models.PendingCert{ServerID: serverID, CertID: certID}
	_ = d.DB.Where("server_id = ? AND cert_id = ?", serverID, certID).
		Assign(map[string]any{"status": "pending"}).
		FirstOrCreate(&pc).Error
}

// clearPendingCert 证书已确认落盘，删掉待推记录。
func (d *Deps) clearPendingCert(serverID, certID uint64) {
	_ = d.DB.Where("server_id = ? AND cert_id = ?", serverID, certID).
		Delete(&models.PendingCert{}).Error
}

// pushCertToServer 把一张证书推给指定服务器（push_cert）。
// 失败落 (server_id, cert_id) 待推记录，由节点上线对账或手动补推。
func (d *Deps) pushCertToServer(serverID, certID uint64) error {
	if d.Hub == nil {
		return fmt.Errorf("节点网关未初始化")
	}
	var cert models.Cert
	if err := d.DB.First(&cert, certID).Error; err != nil {
		// 证书已删除：待推记录没有意义，顺手清掉
		d.clearPendingCert(serverID, certID)
		return fmt.Errorf("证书 %d 不存在: %w", certID, err)
	}
	res, err := d.Hub.Ask(serverID, protocol.MsgPushCert,
		protocol.PushCertPayload{Domain: contracts.CertStorageKey(cert.ID), CertPEM: cert.CertPEM, KeyPEM: cert.KeyPEM},
		nodegate.AskTimeout)
	if err != nil {
		d.markPendingCert(serverID, certID)
		return err
	}
	if res == nil || !res.OK {
		msg := "无回执"
		if res != nil && res.Error != "" {
			msg = res.Error
		}
		d.markPendingCert(serverID, certID)
		return fmt.Errorf("节点拒绝证书 %s: %s", cert.Domain, msg)
	}
	d.clearPendingCert(serverID, certID)
	return nil
}

// pushCertToUsers 将证书推送到引用它的入站所在节点（按服务器去重）。
// 节点离线时落待推记录，上线后由 ReconcileServerCerts 补推（证书变更不阻塞 API）。
func (d *Deps) pushCertToUsers(cert *models.Cert) {
	for _, serverID := range d.certServerIDs(cert.ID) {
		if err := d.pushCertToServer(serverID, cert.ID); err != nil {
			log.Printf("certs: 推送证书 %s 到节点 %d 失败: %v（已记待推）", cert.Domain, serverID, err)
		}
	}
}

// ReconcileServerCerts 节点上线对账：把该服务器所有启用 TLS 入站引用的证书全量推一遍，再清理过期 pending。
// 注意：此处不执行旧证书目录 GC——上线时节点可能仍有 pending 待推送配置或 auth 检出的磁盘偏离（needRepair），
// 目录 GC 统一由 nodegate.ServeWS / PushPending 在配置同步与偏离修复落定后通过 CertGC 触发，防止提前删掉现役/回滚证书。
func (d *Deps) ReconcileServerCerts(serverID uint64) {
	if d.Hub == nil {
		return
	}
	certIDs := d.serverEffectiveCertIDs(serverID)
	seen := make(map[uint64]bool, len(certIDs))
	for _, id := range certIDs {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		if err := d.pushCertToServer(serverID, id); err != nil {
			log.Printf("certs: 节点 %d 证书对账补推 %d 失败: %v", serverID, id, err)
		}
	}
	// 引用关系已消失、但仍挂着 pending 的证书（入站被删/解绑/改为非 TLS）：不必再推，直接清掉。
	var stale []models.PendingCert
	if err := d.DB.Where("server_id = ? AND status = ?", serverID, "pending").Find(&stale).Error; err == nil {
		for _, pc := range stale {
			if !seen[pc.CertID] {
				_ = d.DB.Delete(&models.PendingCert{}, pc.ID).Error
			}
		}
	}
}

// serverEffectiveCertIDs 返回该服务器所有启用 TLS 的入站引用的证书 ID（去重，含禁用入站：文件保留，启用时无需再推）。
func (d *Deps) serverEffectiveCertIDs(serverID uint64) []uint64 {
	var inbounds []models.Inbound
	if err := d.DB.Select("cert_id", "protocol", "type", "stream_settings").
		Where("server_id = ? AND cert_id IS NOT NULL AND cert_id > 0", serverID).
		Find(&inbounds).Error; err != nil {
		log.Printf("certs: 节点 %d 证书引用查询失败: %v", serverID, err)
		return nil
	}
	seen := make(map[uint64]bool, len(inbounds))
	out := make([]uint64, 0, len(inbounds))
	for _, inb := range inbounds {
		if inb.CertID == nil || *inb.CertID == 0 || seen[*inb.CertID] {
			continue
		}
		if !xray.InboundUsesTLS(inb.Protocol, inb.Type, inb.StreamSettings) {
			continue
		}
		seen[*inb.CertID] = true
		out = append(out, *inb.CertID)
	}
	return out
}

// serverCertDomains 该服务器入站引用的证书落盘目录键全集（含禁用入站：文件保留，重新启用时无需再推）。
func (d *Deps) serverCertDomains(serverID uint64) []string {
	certIDs := d.serverEffectiveCertIDs(serverID)
	if len(certIDs) == 0 {
		return nil
	}
	keys := make([]string, 0, len(certIDs))
	for _, id := range certIDs {
		keys = append(keys, contracts.CertStorageKey(id))
	}
	return keys
}

// SyncServerCertsIfSynced 仅在节点当前无 pending 待推送配置时执行证书目录 GC，
// 防止在「换证/解绑」新配置尚未成功应用前提前删掉旧证书目录（导致运行中或回滚失败）。
func (d *Deps) SyncServerCertsIfSynced(serverID uint64) {
	if d.Config != nil {
		if p, err := d.Config.GetPending(serverID); err == nil && p != nil && p.Status != "pushed" {
			return
		}
	}
	d.SyncServerCerts(serverID)
}

// SyncServerCerts 让节点上的托管证书目录与当前引用集合对齐（GC 解绑/删除后的遗留目录）。
// 只在 agent 声明 CapSyncCerts 时下发；旧 agent 忽略未知消息，不必等它。
func (d *Deps) SyncServerCerts(serverID uint64) {
	if d.Hub == nil {
		return
	}
	var srv models.Server
	if err := d.DB.Select("id", "agent_caps").First(&srv, serverID).Error; err != nil || !srv.HasAgentCap(protocol.CapSyncCerts) {
		return
	}
	res, err := d.Hub.Ask(serverID, protocol.MsgSyncCerts,
		protocol.SyncCertsPayload{Domains: d.serverCertDomains(serverID)}, nodegate.AskTimeout)
	if err != nil {
		log.Printf("certs: 节点 %d 证书目录 GC 失败: %v", serverID, err)
		return
	}
	if res == nil || !res.OK {
		msg := "无回执"
		if res != nil && res.Error != "" {
			msg = res.Error
		}
		log.Printf("certs: 节点 %d 证书目录 GC 被拒绝: %s", serverID, msg)
	}
}

// serverCAIDs 返回某服务器「中继出站 → 目标入站 → 证书 → 托管 CA」链路上需要的 CA ID。
// 只算启用的出站与启用的入站：它们生成的配置才可能引用 CA 证书。
func (d *Deps) serverCAIDs(serverID uint64) []uint64 {
	var refInboundIDs []uint64
	if err := d.DB.Model(&models.ServerOutbound{}).
		Where("server_id = ? AND enabled = ? AND inbound_ref IS NOT NULL", serverID, true).
		Pluck("inbound_ref", &refInboundIDs).Error; err != nil || len(refInboundIDs) == 0 {
		return nil
	}
	// 与 services.buildGenerateContext 对齐：目标入站不看 enabled（出站仍可能引用它），
	// 但仅限实际启用 TLS 的入站，忽略非 TLS 入站上可能残留的历史 cert_id。
	var refInbounds []models.Inbound
	if err := d.DB.Select("cert_id", "protocol", "type", "stream_settings").
		Where("id IN ? AND cert_id IS NOT NULL AND cert_id > 0", refInboundIDs).
		Find(&refInbounds).Error; err != nil || len(refInbounds) == 0 {
		return nil
	}
	certIDs := make([]uint64, 0, len(refInbounds))
	for i := range refInbounds {
		if refInbounds[i].CertID != nil && *refInbounds[i].CertID != 0 && refInbounds[i].UsesTLS() {
			certIDs = append(certIDs, *refInbounds[i].CertID)
		}
	}
	if len(certIDs) == 0 {
		return nil
	}
	var caIDs []uint64
	if err := d.DB.Model(&models.Cert{}).
		Where("id IN ? AND ca_id IS NOT NULL", certIDs).
		Pluck("ca_id", &caIDs).Error; err != nil {
		return nil
	}
	seen := map[uint64]bool{}
	out := make([]uint64, 0, len(caIDs))
	for _, id := range caIDs {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// pushCAToServer 把单个托管 CA 的公钥推给节点（push_ca，落盘 <certs_dir>/ca/<id>.crt）。
func (d *Deps) pushCAToServer(serverID, caID uint64) error {
	if d.Hub == nil {
		return fmt.Errorf("节点网关未初始化")
	}
	var ca models.CACert
	if err := d.DB.First(&ca, caID).Error; err != nil {
		return fmt.Errorf("CA %d 不存在: %w", caID, err)
	}
	_, err := d.Hub.Ask(serverID, protocol.MsgPushCA,
		protocol.PushCAPayload{ID: ca.ID, Name: ca.Name, CertPEM: ca.CACertPEM},
		nodegate.AskTimeout)
	return err
}

// PushPendingCAs 按需把该服务器中继链路用到的 CA 公钥补推到节点。
// 由 nodegate.PushPending 在重算/推送配置前同步调用：certificateFile 生效前文件必须已落盘。
// 未声明 push_ca 的旧 agent 直接跳过（生成侧走内联 PEM，见 services.buildGenerateContext）。
func (d *Deps) PushPendingCAs(serverID uint64) {
	// 旧 agent 根本没有 push_ca：既不需要推，也不能推——未知消息不回帧，只会白等 Ask 超时。
	// 这类节点生成配置时走内联 PEM（services.buildGenerateContext 同源判定）。
	var srv models.Server
	if err := d.DB.Select("id", "agent_caps").First(&srv, serverID).Error; err != nil || !srv.HasAgentCap(protocol.CapPushCA) {
		return
	}
	for _, caID := range d.serverCAIDs(serverID) {
		if err := d.pushCAToServer(serverID, caID); err != nil {
			log.Printf("certs: 推送 CA %d 到节点 %d 失败: %v（配置将保持内联 CA 直到下次重推）", caID, serverID, err)
		}
	}
}
