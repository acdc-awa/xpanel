package services

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/models"
)

// 站点设置键（2026-08-14 批7 设置域，17 号 P0 ①——分组式站点设置；
// 2026-08-24 四端口拆分：web_base 与 subscribe_port 退役——端口全部走 env/配置，web_base 由域名分流取代）。
const (
	SettingAppName           = "app_name"            // 系统标题（注入 <title> + 订阅文件名）
	SettingAppDesc           = "app_description"     // 站点描述
	SettingLogo              = "logo"                // LOGO URL（注入 window.__PANEL_SETTINGS__）
	SettingFavicon           = "favicon"             // favicon URL（注入 <link rel="icon">）
	SettingSubscribeDomain   = "subscribe_domain"    // 订阅域名（预留：多域名分发 P2）
	SettingSubscribeURL      = "subscribe_url"       // 订阅对外根 URL（如 https://sub.example.com）
	SettingSubscribePath     = "subscribe_path"      // 订阅路径前缀（如 /sub，/ehisnodn）
	SettingSubDenyCode       = "sub_deny_code"       // 订阅端口非订阅路径/无效 token 的统一错误码（404|401，空=404）
	SettingSubCleanUA        = "sub_clean_ua"        // 订阅爬虫清洗（1=开启，阻断 curl/python/空UA）
	SettingSubStrictUA       = "sub_strict_ua"       // 严格客户端模式（1=仅放行知名代理客户端）
	SettingSubBlockedUA      = "sub_blocked_ua"      // 自定义封禁 UA 关键词（逗号分隔）
	SettingSubProfileTitle   = "sub_profile_title"   // Clash 订阅标题（Content-Disposition filename；空=回退站点名称）
	SettingSubUpdateInterval = "sub_update_interval" // Clash Profile-Update-Interval（小时；空=默认 24）
	SettingTOSURL            = "tos_url"             // 服务条款 URL
	SettingStopRegister      = "stop_register"       // 关闭注册（1=关闭，注册接口拒绝）
	SettingCurrency          = "currency"            // 货币代码（CNY/USD）
	SettingCurrencySymbol    = "currency_symbol"     // 货币符号（¥/$）

	// 节点上报周期（2026-09-01，设置页「节点上报」；agent_settings 消息下发到节点）。
	// 缩短上报周期可加快超额/到期用户的踢除时效（配合事件驱动处置，最坏延迟≈上报周期）。
	SettingAgentReportInterval = "agent_report_interval" // 流量上报周期（秒，默认 30）
	// SettingAgentHeartbeatInterval 兼容旧版 Agent 的状态心跳周期（秒，默认 5）；
	// 协商 telemetry_v2 的新 Agent 已停发周期 heartbeat，改由 metrics + online + node_event 分流。
	SettingAgentHeartbeatInterval = "agent_heartbeat_interval"
	// SettingAgentMetricsInterval 整机实时指标周期（秒，默认 3，下限 2）：CPU/内存/磁盘/网速/连接数/网卡计数。
	SettingAgentMetricsInterval = "agent_metrics_interval"
	// SettingAgentOnlineInterval 在线用户与每用户速率上报周期（秒，telemetry_v2，默认 5，下限 2）。
	SettingAgentOnlineInterval = "agent_online_interval"
)

// SiteKeys 站点分组全部键（设置页「站点」tab；SetSiteGroup 白名单）。
var SiteKeys = []string{
	SettingAppName, SettingAppDesc, SettingLogo, SettingFavicon,
	SettingSubscribeDomain, SettingSubscribeURL, SettingSubscribePath, SettingSubDenyCode,
	SettingSubCleanUA, SettingSubStrictUA, SettingSubBlockedUA,
	SettingSubProfileTitle, SettingSubUpdateInterval,
	SettingTOSURL, SettingStopRegister, SettingCurrency, SettingCurrencySymbol,
}

// SubDenyCode 订阅端口统一拒绝错误码：非订阅路径 / 无效 token 时按设置返回 404 或 401
// （防探测默认 404；401 用于希望客户端感知鉴权失败的部署）。
func SubDenyCode(db *gorm.DB) int {
	switch GetSetting(db, SettingSubDenyCode) {
	case "401":
		return 401
	default:
		return 404
	}
}

// SubscribePath 订阅端口入口路径（设置页 subscribe_path；空或非法值回退缺省 /sub）。
func SubscribePath(db *gorm.DB) string {
	p := strings.TrimSpace(GetSetting(db, SettingSubscribePath))
	if p == "" || ValidateSubscribePath(p) != nil {
		return "/sub"
	}
	return p
}

// ValidateSubscribePath 校验 subscribe_path，保证可直接拼接到 Gin 路由 `{path}/:token` 而不会 panic。
func ValidateSubscribePath(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	if v == "/" || !strings.HasPrefix(v, "/") {
		return errors.New("订阅路径必须为以 / 开头的具体路径（例如 /sub 或 /ehisnodn，不能是根路径）")
	}
	if strings.HasSuffix(v, "/") {
		return errors.New("订阅路径不能以 / 结尾")
	}
	if strings.Contains(v, "//") {
		return errors.New("订阅路径不能包含连续斜杠 //")
	}
	if strings.ContainsAny(v, ":*?\\# \t\r\n") {
		return errors.New("订阅路径不能包含 : * ? # \\ 或空白字符")
	}
	if len(v) > 128 {
		return errors.New("订阅路径过长（最多 128 字符）")
	}
	return nil
}

// SubProfileTitle Clash 订阅标题（2026-09-08 管理端可自定义；设置页 sub_profile_title，
// 空=回退站点名称 app_name。调用方仍需做头部安全字符剥离与最终空值兜底）。
func SubProfileTitle(db *gorm.DB) string {
	if t := strings.TrimSpace(GetSetting(db, SettingSubProfileTitle)); t != "" {
		return t
	}
	return strings.TrimSpace(GetSetting(db, SettingAppName))
}

// SubUpdateIntervalHours Clash Profile-Update-Interval（小时；设置页 sub_update_interval，
// 缺省 24，clamp 1–168——过短徒增拉取压力，过长客户端配置漂移周期不可控）。
func SubUpdateIntervalHours(db *gorm.DB) int {
	n := 24
	if v := strings.TrimSpace(GetSetting(db, SettingSubUpdateInterval)); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			n = p
		}
	}
	if n < 1 {
		n = 1
	}
	if n > 168 {
		n = 168
	}
	return n
}

// GetSetting 读取单个设置（DB 直读；不存在返回空串）。设置写入极少，无需缓存。
func GetSetting(db *gorm.DB, key string) string {
	var s models.Setting
	if err := db.Where("key = ?", key).First(&s).Error; err != nil {
		return ""
	}
	return s.Value
}

// AgentReportIntervalSec 节点流量上报周期（秒；缺省 30，clamp 5–1800，与 agent 端 clamp 一致）。
func AgentReportIntervalSec(db *gorm.DB) int {
	return clampIntervalSec(GetSetting(db, SettingAgentReportInterval), 30)
}

// AgentHeartbeatIntervalSec 兼容旧版 Agent 的状态心跳周期（秒；缺省 5，clamp 3–1800）。
func AgentHeartbeatIntervalSec(db *gorm.DB) int {
	return clampIntervalSecWithMin(GetSetting(db, SettingAgentHeartbeatInterval), 5, 3)
}

// AgentMetricsIntervalSec 节点整机实时指标周期（秒；缺省 3，clamp 2–1800）。
func AgentMetricsIntervalSec(db *gorm.DB) int {
	return clampIntervalSecWithMin(GetSetting(db, SettingAgentMetricsInterval), 3, 2)
}

// AgentOnlineIntervalSec 在线用户与每用户速率上报周期（秒；telemetry_v2，缺省 5，clamp 2–1800）。
func AgentOnlineIntervalSec(db *gorm.DB) int {
	return clampIntervalSecWithMin(GetSetting(db, SettingAgentOnlineInterval), 5, 2)
}

// clampIntervalSecWithMin 解析秒数设置：空/非法回退默认值，并收敛到 [minVal, 1800] 区间。
func clampIntervalSecWithMin(v string, def int, minVal int) int {
	n := def
	if v != "" {
		if p, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && p > 0 {
			n = p
		}
	}
	if n < minVal {
		n = minVal
	}
	if n > 1800 {
		n = 1800
	}
	return n
}

// clampIntervalSec 解析秒数设置：空/非法回退默认值，并收敛到 agent 端可接受区间（下限 5s）。
func clampIntervalSec(v string, def int) int {
	return clampIntervalSecWithMin(v, def, 5)
}

// SetSetting 保存单个设置（upsert）。
func SetSetting(db *gorm.DB, key, value string) error {
	var s models.Setting
	err := db.Where("key = ?", key).First(&s).Error
	if err == nil {
		return db.Model(&s).Update("value", value).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return db.Create(&models.Setting{Key: key, Value: value}).Error
	}
	return err
}

// StopRegister 注册是否关闭（stop_register=1）。
func StopRegister(db *gorm.DB) bool {
	return GetSetting(db, SettingStopRegister) == "1"
}

// SiteService 站点设置（管理端「设置」页）。四端口拆分后无 web_base——
// 面板/订阅域名分流由反代承担，程序内全部路径均为根路径语义。
type SiteService struct {
	DB *gorm.DB
}

// NewSiteService 构造站点设置服务。
func NewSiteService(db *gorm.DB) *SiteService {
	return &SiteService{DB: db}
}

// SiteGroup 读取站点分组全部键（DB 直读，改完立即生效）。
func (s *SiteService) SiteGroup() map[string]string {
	out := make(map[string]string, len(SiteKeys))
	for _, k := range SiteKeys {
		out[k] = GetSetting(s.DB, k)
	}
	return out
}

// SetSiteGroup 保存站点分组（整体覆盖；仅接受白名单键）。
func (s *SiteService) SetSiteGroup(vals map[string]string) error {
	for k := range vals {
		ok := false
		for _, known := range SiteKeys {
			if k == known {
				ok = true
				break
			}
		}
		if !ok {
			return errors.New("未知设置键: " + k)
		}
	}
	for k, v := range vals {
		switch k {
		case SettingStopRegister:
			if v != "" && v != "0" && v != "1" {
				return errors.New("关闭注册仅接受 1（关闭）/ 0（开放）")
			}
		case SettingCurrencySymbol:
			if len(v) > 8 {
				return errors.New("货币符号过长（最多 8 字符）")
			}
		case SettingAppName:
			if len(v) > 64 {
				return errors.New("站点名称过长（最多 64 字符）")
			}
		case SettingLogo, SettingFavicon:
			if strings.HasPrefix(v, "data:image/") {
				if len(v) > 2*1024*1024 {
					return errors.New("图片 Base64 数据过大（最大支持 2MB）")
				}
			} else if len(v) > 2048 {
				return errors.New("URL 过长（最多 2048 字符）")
			}
		case SettingSubscribeDomain, SettingSubscribeURL, SettingTOSURL:
			if len(v) > 1024 {
				return errors.New("URL 过长（最多 1024 字符）")
			}
		case SettingSubscribePath:
			v = strings.TrimSpace(v)
			if err := ValidateSubscribePath(v); err != nil {
				return err
			}
			vals[k] = v
		case SettingSubDenyCode:
			if v != "" && v != "404" && v != "401" {
				return errors.New("订阅拒绝错误码仅接受 404 或 401（留空=404）")
			}
		case SettingSubCleanUA, SettingSubStrictUA:
			if v != "" && v != "0" && v != "1" {
				return errors.New("开关仅接受 1（启用）/ 0（关闭）")
			}
		case SettingSubBlockedUA:
			if len(v) > 500 {
				return errors.New("封禁 UA 列表过长（最多 500 字符）")
			}
		case SettingSubProfileTitle:
			if len(v) > 64 {
				return errors.New("订阅标题过长（最多 64 字符）")
			}
		case SettingSubUpdateInterval:
			if v != "" {
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 1 || n > 168 {
					return errors.New("订阅更新间隔需为 1–168 小时的整数（留空=默认 24）")
				}
			}
		}
	}
	for k, v := range vals {
		if err := SetSetting(s.DB, k, v); err != nil {
			return err
		}
	}
	return nil
}

// AgentSettingsGroup 读取「节点上报」分组（DB 直读；返回归一化后的生效值而非原始串）。
func AgentSettingsGroup(db *gorm.DB) map[string]string {
	return map[string]string{
		SettingAgentReportInterval:    strconv.Itoa(AgentReportIntervalSec(db)),
		SettingAgentHeartbeatInterval: strconv.Itoa(AgentHeartbeatIntervalSec(db)),
		SettingAgentMetricsInterval:   strconv.Itoa(AgentMetricsIntervalSec(db)),
		SettingAgentOnlineInterval:    strconv.Itoa(AgentOnlineIntervalSec(db)),
	}
}

// SaveAgentSettingsGroup 保存「节点上报」分组（仅接受白名单键）。
// 各键下限不同：上报 5s（每轮要落盘 + 写库）、旧心跳 3s、实时指标 2s、在线用户 2s。
func SaveAgentSettingsGroup(db *gorm.DB, vals map[string]string) error {
	allowed := map[string]int{
		SettingAgentReportInterval:    5,
		SettingAgentHeartbeatInterval: 3,
		SettingAgentMetricsInterval:   2,
		SettingAgentOnlineInterval:    2,
	}
	parsed := map[string]string{}
	for k, v := range vals {
		minSec, ok := allowed[k]
		if !ok {
			return errors.New("未知设置键: " + k)
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < minSec || n > 1800 {
			return fmt.Errorf("周期需为 %d–1800 秒的整数", minSec)
		}
		parsed[k] = strconv.Itoa(n)
	}
	for k, v := range parsed {
		if err := SetSetting(db, k, v); err != nil {
			return err
		}
	}
	return nil
}
