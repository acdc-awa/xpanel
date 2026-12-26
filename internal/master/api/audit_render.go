package api

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/acdc-awa/xpanel/internal/models"
)

// auditRenderedView 对齐前端 web/src/utils/auditRender.ts 的标题与摘要输出，
// 供关键词搜索（列表与导出共用）直接匹配页面上实际展示的中文标题与摘要，
// 避免在 SQL 层再维护一套易漂移的近似映射表。
type auditRenderedView struct {
	Title   string
	Summary string
	Method  string
}

var auditCommandLabels = map[string]string{
	"push_config":   "推送服务器配置",
	"restart_xray":  "重启 Xray",
	"upgrade_agent": "升级 Agent",
	"get_status":    "查询服务器状态",
	"get_logs":      "查看服务器日志",
}

type auditRenderCtx struct {
	action  string
	method  string
	params  map[string]string
	target  string
	body    map[string]any
	summary string
}

func (c *auditRenderCtx) targetID() string {
	if id := c.params["id"]; id != "" {
		return " #" + id
	}
	return ""
}

func (c *auditRenderCtx) nameOf(keys ...string) string {
	if len(keys) == 0 {
		keys = []string{"name", "tag", "title", "domain", "email"}
	}
	for _, k := range keys {
		if s, ok := c.body[k].(string); ok && s != "" {
			return "「" + s + "」"
		}
	}
	if c.target != "" {
		return "「" + c.target + "」"
	}
	return ""
}

func (c *auditRenderCtx) buildSummary(verb, name string) string {
	return verb + c.targetID() + name
}

func auditToFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case json.Number:
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case string:
		if strings.TrimSpace(x) == "" {
			return 0, true
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case nil:
		return 0, true
	default:
		return 0, false
	}
}

func auditStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// formatAuditMoney 对齐前端 formatMoney（分 → ¥1,460.00）。
func formatAuditMoney(v any) string {
	n, ok := auditToFloat(v)
	if !ok {
		return auditStr(v)
	}
	neg := n < 0
	if neg {
		n = -n
	}
	raw := fmt.Sprintf("%.2f", n/100)
	dot := strings.IndexByte(raw, '.')
	intPart, fracPart := raw, ""
	if dot >= 0 {
		intPart, fracPart = raw[:dot], raw[dot:]
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	b.WriteString("¥")
	for i := 0; i < len(intPart); i++ {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(intPart[i])
	}
	b.WriteString(fracPart)
	return b.String()
}

func auditFormatCount(v any) string {
	f, ok := auditToFloat(v)
	if !ok {
		return "0"
	}
	if f == math.Trunc(f) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func auditDispatchSummary(ctx *auditRenderCtx) {
	a := ctx.action
	switch {
	case strings.HasPrefix(a, "plans"):
		nm := ctx.nameOf()
		if ctx.method == "DELETE" {
			ctx.summary = ctx.buildSummary("删除套餐", nm)
		} else if ctx.method == "POST" {
			ctx.summary = ctx.buildSummary("创建套餐", nm)
		} else {
			ctx.summary = ctx.buildSummary("修改套餐", nm)
		}

	case strings.HasPrefix(a, "gift-cards"):
		if ctx.method == "DELETE" {
			verb := "作废礼品卡"
			if strings.HasSuffix(a, ".purge") {
				verb = "彻底删除礼品卡"
			}
			ctx.summary = ctx.buildSummary(verb, "")
		} else {
			count := auditFormatCount(ctx.body["count"])
			face := formatAuditMoney(ctx.body["face_value_cents"])
			ctx.summary = "生成礼品卡 ×" + count + "（面值 " + face + "）"
		}

	case strings.HasPrefix(a, "invitations"):
		if ctx.method == "DELETE" {
			ctx.summary = ctx.buildSummary("作废邀请码", ctx.nameOf("code"))
		} else {
			count := auditFormatCount(ctx.body["count"])
			ctx.summary = "批量生成邀请码 ×" + count
		}

	case strings.HasPrefix(a, "users"):
		switch {
		case strings.HasSuffix(a, ".toggle"):
			ctx.summary = ctx.buildSummary("封禁/解封用户", ctx.nameOf())
		case strings.HasSuffix(a, ".2fa.disable"):
			ctx.summary = ctx.buildSummary("关闭用户两步验证", ctx.nameOf())
		case strings.HasSuffix(a, ".reset-traffic"):
			ctx.summary = ctx.buildSummary("重置用户流量", ctx.nameOf())
		case strings.HasSuffix(a, ".balance"):
			ctx.summary = ctx.buildSummary("调整用户余额", ctx.nameOf())
		case strings.HasSuffix(a, ".subscribe-token.reset"):
			ctx.summary = ctx.buildSummary("重置订阅 Token", ctx.nameOf())
		case ctx.method == "DELETE":
			ctx.summary = ctx.buildSummary("删除用户", ctx.nameOf())
		case ctx.method == "POST":
			ctx.summary = ctx.buildSummary("创建用户", ctx.nameOf("email"))
		default:
			ctx.summary = ctx.buildSummary("修改用户", ctx.nameOf("email"))
		}

	case strings.HasPrefix(a, "servers"):
		if strings.HasSuffix(a, ".command") {
			typ := auditStr(ctx.body["type"])
			lbl := auditCommandLabels[typ]
			if lbl == "" {
				lbl = typ
			}
			if lbl == "" {
				lbl = "未知"
			}
			ctx.summary = ctx.buildSummary("服务器指令："+lbl, ctx.nameOf())
			return
		}
		if strings.HasSuffix(a, ".reset-secret") {
			ctx.summary = ctx.buildSummary("重置服务器密钥", "")
			return
		}
		if strings.HasSuffix(a, ".generate-config") {
			ctx.summary = ctx.buildSummary("重新生成服务器配置", "")
			return
		}
		del := ctx.method == "DELETE"
		prefix := "配置"
		if del {
			prefix = "删除"
		}
		switch {
		case strings.Contains(a, ".outbounds"):
			ctx.summary = ctx.buildSummary(prefix+"服务器出站", "")
		case strings.Contains(a, ".routing"):
			ctx.summary = ctx.buildSummary(prefix+"服务器路由规则", "")
		case strings.Contains(a, ".layers"):
			ctx.summary = ctx.buildSummary(prefix+"分层规则", "")
		case del:
			ctx.summary = ctx.buildSummary("删除服务器", ctx.nameOf())
		case ctx.method == "POST":
			ctx.summary = ctx.buildSummary("创建服务器", ctx.nameOf())
		default:
			ctx.summary = ctx.buildSummary("修改服务器", ctx.nameOf())
		}

	case strings.HasPrefix(a, "inbounds"):
		switch {
		case strings.HasSuffix(a, ".toggle"):
			ctx.summary = ctx.buildSummary("启停入站", ctx.nameOf())
		case ctx.method == "DELETE":
			ctx.summary = ctx.buildSummary("删除入站", ctx.nameOf())
		case ctx.method == "POST":
			ctx.summary = ctx.buildSummary("新建入站", ctx.nameOf())
		default:
			ctx.summary = ctx.buildSummary("修改入站", ctx.nameOf())
		}

	case strings.HasPrefix(a, "certs"):
		domain := ctx.nameOf("domain")
		switch {
		case strings.Contains(a, "self-signed"):
			ctx.summary = "签发自签名证书" + domain
		case ctx.method == "DELETE":
			ctx.summary = ctx.buildSummary("删除证书", domain)
		case ctx.method == "POST":
			ctx.summary = "上传证书" + domain
		default:
			ctx.summary = ctx.buildSummary("更新证书", domain)
		}

	case strings.HasPrefix(a, "access-points"):
		switch {
		case strings.HasSuffix(a, ".target"):
			ctx.summary = ctx.buildSummary("设置接入点目标", "")
		case ctx.method == "DELETE":
			ctx.summary = ctx.buildSummary("删除接入点", ctx.nameOf())
		case ctx.method == "POST":
			ctx.summary = ctx.buildSummary("新建接入点", ctx.nameOf())
		default:
			ctx.summary = ctx.buildSummary("修改接入点", ctx.nameOf())
		}

	case strings.HasPrefix(a, "permission-groups"):
		if strings.HasSuffix(a, ".access-points") {
			suffix := ""
			if ids, ok := ctx.body["access_point_ids"].([]any); ok {
				suffix = fmt.Sprintf("（%d 个）", len(ids))
			}
			ctx.summary = ctx.buildSummary("设置权限组接入点", suffix)
			return
		}
		if strings.HasSuffix(a, ".preview-template") {
			ctx.summary = ctx.buildSummary("预览权限组订阅模板", "")
			return
		}
		if strings.HasSuffix(a, ".sub-template") {
			if ctx.method == "DELETE" {
				ctx.summary = ctx.buildSummary("转为自定义订阅模板", ctx.nameOf())
				return
			}
			tplName := ""
			if s, ok := ctx.body["sub_template_name"].(string); ok {
				tplName = strings.TrimSpace(s)
			}
			suffix := ""
			if tplName != "" {
				suffix = "（模板「" + tplName + "」）"
			} else if id, ok := ctx.body["sub_template_id"].(float64); ok {
				suffix = fmt.Sprintf("（模板 #%s）", auditFormatCount(id))
			}
			ctx.summary = ctx.buildSummary("绑定订阅模板", ctx.nameOf()+suffix)
			return
		}
		del := ctx.method == "DELETE"
		nm := ctx.nameOf()
		_, hasTpl := ctx.body["clash_template"]
		hasRest := false
		for k := range ctx.body {
			if k != "clash_template" {
				hasRest = true
				break
			}
		}
		switch {
		case del:
			ctx.summary = ctx.buildSummary("删除权限组", nm)
		case ctx.method == "POST":
			ctx.summary = ctx.buildSummary("新建权限组", nm)
		case hasTpl && !hasRest:
			ctx.summary = ctx.buildSummary("更新订阅模板", "")
		case hasTpl:
			ctx.summary = ctx.buildSummary("修改权限组", nm+"（含订阅模板）")
		default:
			ctx.summary = ctx.buildSummary("修改权限组", nm)
		}

	case strings.HasPrefix(a, "sub-templates"):
		nm := ctx.nameOf()
		switch {
		case ctx.method == "DELETE":
			ctx.summary = ctx.buildSummary("删除订阅模板", nm)
		case ctx.method == "POST":
			ctx.summary = ctx.buildSummary("新建订阅模板", nm)
		default:
			ctx.summary = ctx.buildSummary("修改订阅模板", nm)
		}

	case strings.HasPrefix(a, "settings"):
		var names []string
		for _, g := range [][2]string{{"site", "站点"}, {"captcha", "人机验证"}, {"agent", "服务器上报"}} {
			if _, ok := ctx.body[g[0]].(map[string]any); ok {
				names = append(names, g[1])
			}
		}
		if len(names) > 0 {
			ctx.summary = "修改系统设置（" + strings.Join(names, " / ") + "）"
		} else {
			ctx.summary = "修改系统设置"
		}

	case strings.HasPrefix(a, "notices"), strings.HasPrefix(a, "notice."):
		if strings.HasSuffix(a, ".toggle") {
			field := auditStr(ctx.body["field"])
			suffix := ""
			if field != "" {
				suffix = "（" + field + "）"
			}
			ctx.summary = ctx.buildSummary("切换公告状态", ctx.nameOf("title")+suffix)
			return
		}
		nm := ctx.nameOf("title")
		switch {
		case ctx.method == "DELETE":
			ctx.summary = ctx.buildSummary("删除公告", nm)
		case ctx.method == "POST":
			ctx.summary = ctx.buildSummary("发布公告", nm)
		default:
			ctx.summary = ctx.buildSummary("更新公告", nm)
		}

	case strings.HasPrefix(a, "topology"):
		ctx.summary = "保存拓扑布局"

	case strings.HasPrefix(a, "backup"):
		ctx.summary = "创建系统备份"

	case strings.HasPrefix(a, "update"):
		ver := ""
		if s, ok := ctx.body["version"].(string); ok {
			ver = s
		}
		if ver != "" {
			ctx.summary = "面板自更新至 " + ver
		} else {
			ctx.summary = "面板自更新"
		}

	default:
		if ctx.summary == "" {
			ctx.summary = ctx.action + ctx.targetID()
		}
	}
}

// auditActionTitle 1:1 对齐前端 web/src/utils/auditRender.ts 的 getActionMeta(...).title。
func auditActionTitle(action, method, detail string) string {
	act := action
	d := detail
	isDel := method == "DELETE" || strings.Contains(d, "DELETE")

	// 1. 节点管理
	if strings.HasPrefix(act, "servers") {
		title := "服务器管理"
		switch {
		case act == "servers":
			title = "创建服务器"
		case strings.HasSuffix(act, ".command"):
			switch {
			case strings.Contains(d, "push_config"):
				title = "推送服务器配置"
			case strings.Contains(d, "restart_xray"):
				title = "重启 Xray"
			case strings.Contains(d, "upgrade_agent"):
				title = "升级 Agent"
			case strings.Contains(d, "get_status"):
				title = "查询服务器状态"
			case strings.Contains(d, "get_logs"):
				title = "查看服务器日志"
			default:
				title = "执行服务器指令"
			}
		case strings.HasSuffix(act, ".xray_start_failed"):
			return "Xray 启动失败报警"
		case strings.HasSuffix(act, ".xray_recovered"):
			return "Xray 已恢复运行"
		case strings.HasSuffix(act, ".reset-secret"):
			title = "重置服务器密钥"
		case strings.HasSuffix(act, ".generate-config"):
			title = "重新生成服务器配置"
		case strings.Contains(act, ".outbounds"):
			if isDel {
				title = "删除服务器出站"
			} else {
				title = "配置服务器出站"
			}
		case strings.Contains(act, ".routing"):
			if isDel {
				title = "删除服务器路由"
			} else {
				title = "配置服务器路由"
			}
		case strings.Contains(act, ".layers"):
			if isDel {
				title = "删除分层规则"
			} else {
				title = "配置分层规则"
			}
		case isDel:
			title = "删除服务器"
		default:
			title = "修改服务器信息"
		}
		return title
	}

	// 2. 用户管理
	if strings.HasPrefix(act, "users") || strings.HasPrefix(act, "invitations") {
		switch {
		case act == "users":
			return "创建新用户"
		case strings.HasSuffix(act, ".toggle"):
			return "启停用户账号"
		case strings.HasSuffix(act, ".2fa.disable"):
			return "关闭两步验证"
		case strings.HasSuffix(act, ".reset-traffic"):
			return "重置用户流量"
		case strings.HasSuffix(act, ".balance"):
			return "调整用户余额"
		case strings.HasPrefix(act, "invitations"):
			if isDel {
				return "作废邀请码"
			}
			return "批量生成邀请码"
		case strings.HasSuffix(act, ".subscribe-token/reset"):
			return "重置订阅 Token"
		case isDel:
			return "删除用户账号"
		default:
			return "修改用户信息"
		}
	}

	// 3. 财务与套餐
	if strings.HasPrefix(act, "plans") ||
		strings.HasPrefix(act, "orders") ||
		strings.HasPrefix(act, "gift-cards") ||
		strings.HasPrefix(act, "billing") ||
		act == "order.pay_balance" ||
		act == "gift_card.redeem" ||
		act == "user.auto_renew" ||
		act == "auto_renew" ||
		act == "subscription_expired" {
		switch {
		case strings.HasPrefix(act, "plans"):
			if act == "plans" {
				return "创建套餐"
			}
			if isDel {
				return "删除套餐"
			}
			return "修改套餐"
		case strings.HasPrefix(act, "orders"):
			if strings.Contains(d, "confirm") || strings.Contains(act, "confirm") {
				return "确认订单"
			}
			if strings.Contains(d, "cancel") || strings.Contains(act, "cancel") {
				return "取消订单"
			}
			return "订单处理"
		case strings.HasPrefix(act, "gift-cards"):
			if strings.HasSuffix(act, ".purge") {
				return "彻底删除礼品卡"
			}
			if isDel {
				return "作废礼品卡"
			}
			return "批量生成礼品卡"
		case act == "order.pay_balance":
			return "余额支付订单"
		case act == "gift_card.redeem":
			return "兑换礼品卡"
		case act == "user.auto_renew":
			return "修改自动续费设置"
		case act == "auto_renew":
			return "自动续费"
		case act == "subscription_expired":
			return "套餐到期退订"
		default:
			return "财务套餐"
		}
	}

	// 4. 入站与证书
	if strings.HasPrefix(act, "inbounds") ||
		strings.HasPrefix(act, "certs") ||
		strings.HasPrefix(act, "ca-certs") ||
		strings.HasPrefix(act, "access-points") ||
		strings.HasPrefix(act, "permission-groups") ||
		strings.HasPrefix(act, "sub-templates") ||
		strings.HasPrefix(act, "xray") ||
		strings.HasPrefix(act, "protocols") {
		switch {
		case strings.HasPrefix(act, "inbounds"):
			if strings.HasSuffix(act, ".toggle") {
				return "启停入站"
			}
			if isDel {
				return "删除入站"
			}
			if act == "inbounds" {
				return "新建入站"
			}
			return "修改入站"
		case strings.HasPrefix(act, "ca-certs"):
			if isDel {
				return "删除 CA 证书"
			}
			if strings.Contains(act, ".issue") {
				return "由 CA 签发证书"
			}
			if strings.Contains(act, "generate") {
				return "生成 CA 证书"
			}
			return "配置 CA 证书"
		case strings.HasPrefix(act, "certs"):
			if strings.Contains(act, "self-signed") {
				return "签发自签名证书"
			}
			if strings.Contains(act, "reissue") {
				return "重新签发证书"
			}
			if isDel {
				return "删除证书"
			}
			if method == "POST" {
				return "上传证书"
			}
			return "更新证书"
		case strings.HasPrefix(act, "access-points"):
			if isDel {
				return "删除接入点"
			}
			return "配置自定义接入点"
		case strings.HasPrefix(act, "permission-groups"):
			if isDel {
				return "删除权限组"
			}
			return "配置权限组"
		case strings.HasPrefix(act, "sub-templates"):
			if isDel {
				return "删除订阅模板"
			}
			if method == "POST" {
				return "新建订阅模板"
			}
			return "修改订阅模板"
		case strings.HasPrefix(act, "xray"):
			if strings.Contains(act, "preview-config") {
				return "预览 Xray 配置"
			}
			return "Xray 工具操作"
		case strings.HasPrefix(act, "protocols"):
			return "协议能力查询"
		default:
			return "入站证书"
		}
	}

	// 5. 系统设置与运维
	if strings.HasPrefix(act, "settings") ||
		strings.HasPrefix(act, "notices") ||
		strings.HasPrefix(act, "notice.") ||
		strings.HasPrefix(act, "backup") ||
		strings.HasPrefix(act, "media") ||
		strings.HasPrefix(act, "topology") ||
		strings.HasPrefix(act, "data") ||
		strings.HasPrefix(act, "update") ||
		strings.HasPrefix(act, "system") ||
		act == "audit.noise_purge" {
		switch {
		case act == "audit.noise_purge":
			return "清理历史审计噪音"
		case strings.HasPrefix(act, "settings"):
			return "修改全局系统设置"
		case strings.HasPrefix(act, "notices") || strings.HasPrefix(act, "notice."):
			if strings.HasSuffix(act, ".toggle") {
				return "切换公告状态"
			}
			if isDel {
				return "删除系统公告"
			}
			return "发布/编辑系统公告"
		case strings.HasPrefix(act, "media"):
			if act == "media.upload" {
				return "上传媒体文件"
			}
			if isDel {
				return "删除媒体文件"
			}
			if method == "PATCH" || strings.HasPrefix(act, "media.") {
				return "重命名媒体文件"
			}
			return "媒体库操作"
		case strings.HasPrefix(act, "backup.create") || act == "backup":
			return "创建数据备份"
		case strings.HasPrefix(act, "backup.upload"):
			return "上传备份文件"
		case strings.HasPrefix(act, "backup.restore"):
			return "恢复数据备份"
		case strings.HasPrefix(act, "backup.rotate"):
			return "清理过期备份"
		case strings.HasPrefix(act, "backup"):
			return "备份操作"
		case strings.HasPrefix(act, "topology"):
			return "保存拓扑布局"
		case act == "data.logs.cleanup":
			return "清理历史日志"
		case act == "data.audit-policy":
			return "更新审计策略"
		case act == "data.vacuum":
			return "压缩数据库"
		case act == "data.compact":
			return "合并日志表"
		case strings.HasPrefix(act, "data"):
			return "数据运维"
		case strings.HasPrefix(act, "update"):
			return "面板自更新"
		case strings.HasPrefix(act, "system"):
			return "系统状态查询"
		default:
			return "系统设置"
		}
	}

	// 6. 认证登录
	if strings.HasPrefix(act, "auth") || strings.HasPrefix(act, "otp.") || act == "subscribe.reset_token" {
		switch act {
		case "auth.login":
			return "账号登录"
		case "auth.login_2fa":
			return "两步验证登录"
		case "auth.login_locked":
			return "登录失败锁定"
		case "auth.2fa_locked":
			return "两步验证锁定"
		case "auth.change_password":
			return "修改密码"
		case "otp.enable":
			return "开启两步验证"
		case "otp.disable":
			return "关闭两步验证"
		case "subscribe.reset_token":
			return "重置订阅凭据"
		default:
			return "身份认证操作"
		}
	}

	return act
}

// renderAuditView 计算单条审计日志的前端同款标题、摘要与 HTTP 方法。
func renderAuditView(action, detail, fallbackTarget string) auditRenderedView {
	if detail == "" {
		return auditRenderedView{
			Title:   auditActionTitle(action, "", ""),
			Summary: "—",
		}
	}

	var parsed any
	isJSONObj := false
	if err := json.Unmarshal([]byte(detail), &parsed); err == nil {
		switch parsed.(type) {
		case map[string]any, []any:
			isJSONObj = true
		}
	}
	if !isJSONObj {
		return auditRenderedView{
			Title:   auditActionTitle(action, "", detail),
			Summary: detail,
		}
	}

	env, _ := parsed.(map[string]any)
	method := ""
	params := map[string]string{}
	target := fallbackTarget
	summary := ""
	var body any

	if v, ok := auditToFloat(env["v"]); env != nil && ok && v == 2 {
		if s, ok := env["method"].(string); ok {
			method = s
		}
		if pm, ok := env["params"].(map[string]any); ok {
			for k, val := range pm {
				if s, ok := val.(string); ok {
					params[k] = s
				}
			}
		}
		if s, ok := env["target"].(string); ok && s != "" {
			target = s
		}
		if s, ok := env["message"].(string); ok && s != "" {
			summary = s
		}
		if _, hasRaw := env["__raw"].(string); hasRaw {
			return auditRenderedView{
				Title:   auditActionTitle(action, method, detail),
				Summary: action + "（详情过长，仅保留原文摘要）",
				Method:  method,
			}
		}
		body = env["body"]
	} else {
		body = parsed
		if strings.IndexByte(action, '.') < 0 {
			method = "POST"
		} else {
			method = "PUT"
		}
	}

	bodyMap, _ := body.(map[string]any)
	if bodyMap == nil {
		bodyMap = map[string]any{}
	}
	ctx := &auditRenderCtx{
		action:  action,
		method:  method,
		params:  params,
		target:  target,
		body:    bodyMap,
		summary: summary,
	}
	auditDispatchSummary(ctx)
	if ctx.summary == "" {
		ctx.summary = action + ctx.targetID()
	}
	return auditRenderedView{
		Title:   auditActionTitle(action, method, detail),
		Summary: ctx.summary,
		Method:  method,
	}
}

// matchAuditKeyword 判断单条审计日志是否命中关键词：
// 先匹配原始字段（action/detail/ip/operator_name/target_name），
// 未命中再匹配与前端完全一致的翻译标题与摘要（title/summary）。
func matchAuditKeyword(l models.AuditLog, lowerKW string) bool {
	if lowerKW == "" {
		return true
	}
	if strings.Contains(strings.ToLower(l.Action), lowerKW) ||
		strings.Contains(strings.ToLower(l.Detail), lowerKW) ||
		strings.Contains(strings.ToLower(l.IP), lowerKW) ||
		strings.Contains(strings.ToLower(l.OperatorName), lowerKW) ||
		strings.Contains(strings.ToLower(l.TargetName), lowerKW) {
		return true
	}
	rendered := renderAuditView(l.Action, l.Detail, l.TargetName)
	return strings.Contains(strings.ToLower(rendered.Title), lowerKW) ||
		strings.Contains(strings.ToLower(rendered.Summary), lowerKW)
}
