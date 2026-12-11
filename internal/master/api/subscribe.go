package api

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/master/subscribe"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// Subscribe GET {subscribe_path}/:token | GET {subscribe_path}?token=xxx —— 订阅生成
// （按 UA 区分 Clash YAML / Base64）。2026-08-24 入口统一后仅由独立订阅端口调用。
func (d *Deps) Subscribe(c *gin.Context) {
	token := strings.TrimSpace(c.Param("token"))
	if token == "" {
		token = strings.TrimSpace(c.Query("token"))
	}
	// 统一拒绝码（设置页 sub_deny_code，默认 404 防探测）：无效/缺失 token 与
	// token 查无用户一律按该码返回，不泄露账号存在性。
	if token == "" {
		util.Fail(c, services.SubDenyCode(d.DB), "订阅链接无效")
		return
	}
	var user models.User
	if err := d.DB.Where("subscribe_token = ?", token).First(&user).Error; err != nil {
		util.Fail(c, services.SubDenyCode(d.DB), "订阅链接无效")
		return
	}
	if user.Status != models.StatusActive {
		util.Fail(c, 403, "账号已被禁用")
		return
	}
	// U13：订阅端到期/超流量过滤（与生成端 filterValidUsers 同源——
	// 过期/超量用户不注入任何节点配置，订阅也应拒绝拉取，避免客户端持有失效配置）。
	// 2026-09-01 快照化：额度读用户行快照列（不再 join plan，套餐下架不影响存量额度判定）。
	if user.ExpireAt != nil && time.Now().After(*user.ExpireAt) {
		// 到期退订后 plan_id 已归零：此时没有可「续费」的套餐，提示重新订购。
		if user.PlanID == 0 {
			util.Fail(c, 403, "套餐已到期，请重新订购套餐")
		} else {
			util.Fail(c, 403, "订阅已过期，请续费后使用")
		}
		return
	}
	if quota := user.EffectiveTrafficBytes(); quota > 0 {
		// 计费口径（2026-09-06 倍率计费）：与节点摘除判定同源，读 billed 两列。
		// 查询失败不得按「已用 0」放行（审计 F5）：订阅是客户端配置的唯一来源，放行已耗尽
		// 用户等于把失效配置交出去；返回暂时不可用让客户端重试，而不是伪装成额度充足。
		up, down, err := d.Traffic.UserBilled(user.ID)
		if err != nil {
			log.Printf("subscribe: 用量查询失败 (user=%d): %v", user.ID, err)
			util.Fail(c, http.StatusServiceUnavailable, "服务暂时不可用，请稍后重试")
			return
		}
		if up+down >= quota {
			util.Fail(c, 403, "流量已用尽，订购套餐后可重置流量")
			return
		}
	}

	// 访问控制单点化（2026-08-23 收口）：订阅只从「用户接入点（AP）」生成——
	// AP 权限组白名单命中用户生效组 → 沿管道解析（直连目标入站，端点可被 CustomHost/Port 覆写）→ 产出节点。
	// 不再为裸入站直接生成订阅节点；无任何可见 AP 即 404。

	// 确定用户生效的权限组 ID（快照化：fallback 读用户行快照列）
	permGroupID := user.EffectiveGroupID()

	// 1. 服务器 / 可用用户入站映射表
	var allServers []models.Server
	_ = d.DB.Find(&allServers).Error
	srvMap := make(map[uint64]models.Server)
	for _, s := range allServers {
		srvMap[s.ID] = s
	}

	var allInbs []models.Inbound
	_ = d.DB.Where("enabled = ?", true).Find(&allInbs).Error
	// J9：入站级 Total/ExpiryTime 过滤（与生成端同源）
	allInbs = services.FilterAvailableInbounds(allInbs)
	inbMap := make(map[uint64]models.Inbound)
	certIDs := make([]uint64, 0)
	for _, i := range allInbs {
		inbMap[i.ID] = i
		if i.CertID != nil && *i.CertID != 0 {
			certIDs = append(certIDs, *i.CertID)
		}
	}
	certMap := make(map[uint64]models.Cert)
	if len(certIDs) > 0 {
		var certs []models.Cert
		_ = d.DB.Where("id IN ?", certIDs).Find(&certs).Error
		for _, cert := range certs {
			certMap[cert.ID] = cert
		}
	}

	// 2. 用户接入点（订阅的唯一入口；严格白名单：未绑定权限组 = 全员不可见）
	// 2026-09-03 组内排序：沿用户生效组在绑定表（permission_group_access_points）的
	// sort_order 遍历——同一接入点绑定多组时可在各组内排不同顺位；同序值回退绑定 ID 稳定序。
	dtos := make([]contracts.ProxyNodeDTO, 0)
	if permGroupID > 0 {
		var links []models.PermissionGroupAccessPoint
		_ = d.DB.Where("permission_group_id = ?", permGroupID).
			Order("sort_order ASC, access_point_id ASC").Find(&links).Error
		if len(links) > 0 {
			ids := make([]uint64, 0, len(links))
			for _, l := range links {
				ids = append(ids, l.AccessPointID)
			}
			var aps []models.UserAccessPoint
			_ = d.DB.Where("enabled = ? AND id IN ?", true, ids).Find(&aps).Error
			apMap := make(map[uint64]models.UserAccessPoint, len(aps))
			for _, ap := range aps {
				apMap[ap.ID] = ap
			}
			for _, link := range links {
				ap, ok := apMap[link.AccessPointID]
				if !ok {
					continue // 已禁用/已删除的接入点不产出节点
				}
				// 订阅管道（与画布预览同源）：目标入站 DTO → AP 消费（命名/端点/客户端 TLS 覆写）
				dto := subscribe.ResolveAPSubscription(&ap, srvMap, inbMap, user.UUID, certMap)
				if dto == nil {
					continue
				}
				dtos = append(dtos, *dto)
			}
		}
	}
	if len(dtos) == 0 {
		util.Fail(c, 404, "暂无可用节点")
		return
	}

	// 按 UA 区分输出；`?format=base64` 强制 Base64（U13：实现原忽略参数）
	ua := strings.ToLower(c.GetHeader("User-Agent"))
	forceBase64 := c.Query("format") == "base64"

	// 权限组订阅模板：绑定模板优先 → 组内副本 → 内置默认（唯一解析入口）
	var clashTemplate string
	if permGroupID > 0 {
		var pg models.PermissionGroup
		if err := d.DB.First(&pg, permGroupID).Error; err == nil {
			clashTemplate = subscribe.ResolvePermissionGroupTemplate(d.DB, &pg).Content
		}
	}
	panelHost := c.Request.Host
	if h, _, err := net.SplitHostPort(panelHost); err == nil {
		panelHost = h
	}

	// 通过 exporter 注册表选择并生成订阅内容
	registry := subscribe.DefaultRegistry()
	var exporter contracts.SubscriptionExporter
	if forceBase64 {
		exporter = registry.Find("base64")
	} else {
		exporter = registry.Match(ua)
	}
	if exporter == nil {
		exporter = registry.Find("base64")
	}

	content, contentType, err := exporter.Export(c.Request.Context(),
		subscribe.UserToSummaryDTO(&user),
		dtos,
		contracts.ExportOptions{
			Template:  clashTemplate,
			PanelHost: panelHost,
		})
	if err != nil {
		util.ServerError(c, "生成订阅失败，请稍后重试")
		return
	}
	c.Header("Content-Type", contentType)
	if strings.Contains(contentType, "yaml") {
		// Clash 响应头三件套（17 号 P0 ⑨）：更新间隔 / 订阅名 / 配置文件网页地址
		// 订阅名 = 订阅标题（sub_profile_title，2026-09-08 管理端可自定义；空回退站点名称）；缺省兜底 xray。
		// 剥离引号/反斜杠/换行防头部破坏；不加 .yaml 后缀，客户端显示的就是设置里配置的文字本身。
		profileName := strings.Map(func(r rune) rune {
			switch r {
			case '"', '\\', '\r', '\n':
				return -1
			}
			return r
		}, services.SubProfileTitle(d.DB))
		if profileName == "" {
			profileName = "xray"
		}
		c.Header("Profile-Update-Interval", strconv.Itoa(services.SubUpdateIntervalHours(d.DB)))
		// Profile-Title（marzban 风格）：V2Box/Streisand 等客户端按该头显示订阅名；UTF-8 原样输出。
		c.Header("Profile-Title", profileName)
		// Content-Disposition 双写：filename* 优先（RFC 5987，UTF-8 百分号编码）——
		// 2026-09-12 实测：只给带引号的 filename 时，部分客户端会把引号一起当成名字（显示成 \"名字\"）；
		// filename 作为老客户端兜底。名字原样使用订阅标题，不追加 .yaml。
		c.Header("Content-Disposition", fmt.Sprintf(
			`attachment; filename="%s"; filename*=UTF-8''%s`,
			profileName, url.PathEscape(profileName),
		))
		webPage := "http://" + c.Request.Host
		if util.IsHTTPSRequest(c.Request) {
			webPage = "https://" + c.Request.Host
		}
		c.Header("Profile-Web-Page-Url", webPage)
	}

	// subscription-userinfo（计费口径：与配额判定同源，用户客户端展示的已用/总量对得上摘除阈值）
	var up, down int64
	if d.Traffic != nil {
		up, down, _ = d.Traffic.UserBilled(user.ID)
	}
	totalBytes := user.EffectiveTrafficBytes() // 快照（0=不限）
	expire := int64(0)
	if user.ExpireAt != nil {
		expire = user.ExpireAt.Unix()
	}
	c.Header("Subscription-Userinfo", subscribe.UserInfoHeader(up, down, totalBytes, expire))

	// ETag / 304 增量
	etag := subscribe.Hash(content)
	if inm := c.GetHeader("If-None-Match"); inm != "" && inm == etag {
		c.Status(304)
		return
	}
	c.Header("ETag", etag)
	c.String(200, content)
}
