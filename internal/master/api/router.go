package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/master/backup"
	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// reTitle 匹配 index.html 中的静态 <title>（含属性、跨行），供站点标题替换。
var reTitle = regexp.MustCompile(`(?is)<title[^>]*>.*?</title>`)

// reMetaDescription 匹配 index.html 中的静态 <meta name="description" ...>，供站点描述替换。
var reMetaDescription = regexp.MustCompile(`(?is)<meta\s+[^>]*name\s*=\s*["']description["'][^>]*>`)

const (
	immutableCacheControl = "public, max-age=31536000, immutable"
	defaultRobotsTxt      = "User-agent: *\nDisallow: /admin/\nDisallow: /api/\n"
)

// maskSensitivePath 对访问日志中的敏感路径脱敏（订阅 token、节点 secret 等）。
func maskSensitivePath(p string) string {
	if strings.HasPrefix(p, "/api/v1/sub/") {
		return "/api/v1/sub/***"
	}
	return p
}

// accessLogFormatter 自定义 Gin 访问日志格式，确保订阅 token 不打全量进日志。
func accessLogFormatter(param gin.LogFormatterParams) string {
	return fmt.Sprintf("[GIN] %s | %3d | %13v | %15s | %-7s %s %#v\n",
		param.TimeStamp.Format("2006/01/02 - 15:04:05"),
		param.StatusCode,
		param.Latency,
		param.ClientIP,
		param.Method,
		maskSensitivePath(param.Path),
		param.ErrorMessage,
	)
}

// NewWebRouter 组装面板端口路由（三端口模型 2026-08-25 拍板：SPA 静态托管与后端 API 合并监听 APP_PORT）。
// 命中 /api/v1/* 与探针路径走 API 处理；其余路径托管前端 SPA（history fallback 注入站点设置）。
// 节点 WebSocket 网关归 NewWSRouter（APP_WS_PORT），订阅归独立订阅端口（APP_SUB_PORT）。
func NewWebRouter(d *Deps) *gin.Engine {
	r := gin.New()
	// ISSUE-12：访问日志对订阅 token 路径脱敏，避免完整 token 进入日志。
	// env=prod 静默运行（2026-09-03）：gin.SetMode(ReleaseMode) 只关 gin 自身 debug 输出，
	// Logger 中间件不受模式影响——按 env 决定是否挂载，否则 prod 仍会刷每请求 [GIN] 日志。
	if d.Cfg == nil || d.Cfg.App.Env != "prod" {
		r.Use(gin.LoggerWithFormatter(accessLogFormatter))
	}
	// 全局只挂 Recovery；请求体上限按分组施加（v1 = 10MB，备份上传单独放宽），
	// 否则无法为单个路由放宽已在全局设置的 MaxBytesReader。
	r.Use(gin.Recovery())

	registerAPI(r, d)
	registerSPA(r, d)
	return r
}

// registerAPI 注册后端 HTTP API 路由（/healthz /readyz 探针 + /api/v1/*）。
func registerAPI(r *gin.Engine, d *Deps) {

	// P2-1：/healthz 为进程存活探针；/readyz 额外检查数据库连通性。
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/readyz", func(c *gin.Context) {
		ready := d.DB != nil
		latency := int64(0)
		if d.DB != nil {
			if sqlDB, err := d.DB.DB(); err == nil {
				ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
				start := time.Now()
				ready = sqlDB.PingContext(ctx) == nil
				latency = time.Since(start).Milliseconds()
				cancel()
			} else {
				ready = false
			}
		}
		if !ready {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "db_latency_ms": latency})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready", "db_latency_ms": latency})
	})

	v1 := r.Group("/api/v1", middleware.BodyLimit(10<<20))
	{
		// 公开配置（captcha site key 等）
		v1.GET("/config", d.PublicConfig)
		// 第三方支付异步回调统一入口（由各插件自行验签）
		v1.Any("/payments/callback/:channel", d.PaymentCallback)

		// 认证（登录/注册限流 5 次/分钟）
		auth := v1.Group("/auth", middleware.RateLimit(5, time.Minute))
		{
			auth.POST("/register", d.Register)
			auth.POST("/login", d.Login)
			// ISSUE-01：verify 单独挂 pending-token 认证中间件，注入 claims 供 handler 使用。
			auth.POST("/2fa/verify", middleware.AuthPending2FA(d.JWT, d.DB), d.TwoFAVerify)
			auth.POST("/forgot", d.ForgotPassword)
			auth.POST("/reset", d.ResetPassword)
			auth.POST("/refresh", d.Refresh)
			auth.POST("/logout", d.Logout)
		}

		// 用户端
		user := v1.Group("/user", middleware.AuthRequired(d.JWT, d.DB), middleware.RequirePwdChanged(d.DB))
		{
			user.GET("/me", d.Me)
			user.GET("/servers", d.UserServers)
			user.GET("/orders", d.UserOrders)
			user.POST("/orders", d.CreateUserOrder)
			user.GET("/orders/:orderNo", d.GetUserOrder)
			user.POST("/orders/:orderNo/pay", middleware.RateLimit(20, time.Minute), d.PayUserOrder)
			user.POST("/orders/:orderNo/cancel", d.CancelUserOrder)
			user.GET("/payment-channels", d.UserPaymentChannels)
			user.POST("/recharges", middleware.RateLimit(10, time.Minute), d.CreateUserRecharge)
			user.GET("/balance-logs", d.UserBalanceLogs)
			user.POST("/password", d.UserChangePassword)
			user.POST("/auto-renew", d.UserAutoRenew)
			user.POST("/2fa/setup", d.UserOTPSetup)
			user.POST("/2fa/confirm", d.UserOTPConfirm)
			user.POST("/2fa/disable", d.UserOTPDisable)
			user.POST("/subscribe/reset", d.UserResetSubscribe)
			user.GET("/notices", d.UserListNotices)
			user.GET("/notifications", d.UserListNotifications)
			user.POST("/notifications/read-all", d.UserMarkAllNotificationsRead)
			user.POST("/notifications/clear-read", d.UserClearReadNotifications)
			user.POST("/notifications/:key/read", d.UserMarkNotificationRead)
			user.DELETE("/notifications/:key", d.UserDeleteNotification)
		}

		// 商店套餐：公开可读，但挂可选鉴权——登录身份用于「可新购/可续费」感知过滤
		// （非持有者只见可新购；持有者额外见自己可续费的当前套餐）
		v1.GET("/plans", middleware.AuthOptional(d.JWT, d.DB), d.PublicPlans)

		// 管理端（需 admin 角色）
		admin := v1.Group("/admin", adminMiddleware(d, 0)...)
		{
			// scope=full（缺省，重聚合）/ realtime（纯内存，高频轮询）
			admin.GET("/dashboard", d.AdminDashboard)
			admin.GET("/system/status", d.AdminSystemStatus)
			// 管理端提醒：派生（不落库）+ 已读指纹；前端顶栏铃铛轮询。
			admin.GET("/notifications", d.AdminListNotifications)
			admin.POST("/notifications/read-all", d.AdminMarkAllNotificationsRead)
			admin.POST("/notifications/clear-read", d.AdminClearReadNotifications)
			admin.POST("/notifications/:key/read", d.AdminMarkNotificationRead)
			admin.DELETE("/notifications/:key", d.AdminDeleteNotification)
			admin.GET("/update/check", d.AdminUpdateCheck)
			admin.GET("/update/status", d.AdminUpdateStatus)
			admin.GET("/update/releases", d.AdminUpdateReleases)
			admin.POST("/update/apply", d.AdminUpdateApply)
			admin.GET("/settings", d.AdminSettings)
			admin.PUT("/settings", d.AdminUpdateSettings)
			admin.GET("/users", d.AdminUsers)
			admin.GET("/users/:id", d.AdminUserDetail)
			admin.GET("/invitations", d.AdminInvitations)
			admin.POST("/invitations", d.AdminCreateInvitations)
			admin.DELETE("/invitations/:id", d.AdminRevokeInvitation)
			admin.GET("/servers", d.AdminServers)
			admin.GET("/servers/agent-version", d.AdminGetAgentVersion)
			admin.GET("/servers/agent-versions", d.AdminGetAgentVersions)
			admin.GET("/servers/xray-versions", d.AdminGetXrayVersions)
			admin.GET("/servers/upgrade-status", d.AdminGetUpgradeStatuses)
			admin.POST("/servers/command", d.AdminServerCommand)
			admin.PUT("/servers/order", d.AdminReorderServers)
			admin.GET("/servers/:id/metrics", d.AdminServerMetrics)
			admin.GET("/servers/:id/online-ips", d.AdminServerOnlineIPs)
			admin.GET("/servers/:id/user-rates", d.AdminServerUserRates)
			admin.POST("/servers", d.AdminCreateServer)
			admin.PUT("/servers/:id", d.AdminUpdateServer)
			admin.PUT("/servers/:id/nic-calibration", d.AdminCalibrateServerNIC)
			admin.DELETE("/servers/:id", d.AdminDeleteServer)
			admin.POST("/servers/:id/reset-secret", d.AdminResetSecret)
			admin.GET("/servers/:id/upgrade-status", d.AdminGetServerUpgradeStatus)
			admin.GET("/servers/:id/config-preview", d.AdminGetServerConfigPreview)
			admin.GET("/servers/:id/outbounds", d.AdminGetServerOutbounds)
			admin.POST("/servers/:id/outbounds", d.AdminCreateServerOutbound)
			admin.PUT("/servers/:id/outbounds/order", d.AdminReorderServerOutbounds)
			admin.PUT("/servers/:id/outbounds/:outbound_id", d.AdminUpdateServerOutbound)
			admin.DELETE("/servers/:id/outbounds/:outbound_id", d.AdminDeleteServerOutbound)
			admin.GET("/servers/:id/routing", d.AdminGetServerRoutingRules)
			admin.POST("/servers/:id/routing", d.AdminCreateServerRoutingRule)
			admin.PUT("/servers/:id/routing/order", d.AdminReorderServerRoutingRules)
			admin.PUT("/servers/:id/routing/:rule_id", d.AdminUpdateServerRoutingRule)
			admin.DELETE("/servers/:id/routing/:rule_id", d.AdminDeleteServerRoutingRule)
			admin.GET("/xray/keys", d.AdminXrayKeys)
			admin.GET("/xray/vlessenc", d.AdminXrayVlessEnc)
			admin.GET("/inbounds", d.AdminInbounds)
			admin.POST("/inbounds", d.AdminCreateInbound)
			admin.PUT("/inbounds/:id", d.AdminUpdateInbound)
			admin.DELETE("/inbounds/:id", d.AdminDeleteInbound)
			admin.POST("/inbounds/:id/toggle", d.AdminToggleInbound)
			admin.GET("/plans", d.AdminPlans)
			admin.POST("/plans", d.AdminCreatePlan)
			admin.PUT("/plans/order", d.AdminReorderPlans)
			admin.PUT("/plans/:id", d.AdminUpdatePlan)
			admin.DELETE("/plans/:id", d.AdminDeletePlan)
			admin.POST("/plans/:id/restore", d.AdminRestorePlan)
			admin.GET("/orders", d.AdminOrders)
			admin.POST("/orders/:orderNo/cancel", d.AdminCancelOrder)
			admin.GET("/audit-logs", d.AdminAuditLogs)
			admin.GET("/audit-logs/export", d.AdminExportAuditLogs)
			admin.GET("/audit-logs/:id", d.AdminAuditLogDetail)
			admin.POST("/backup", d.AdminCreateBackup)
			admin.GET("/backup", d.AdminListBackups)
			admin.POST("/backup/restore", d.AdminRestoreBackup)
			admin.GET("/backup/:file", d.AdminDownloadBackup)
			admin.DELETE("/backup/:file", d.AdminDeleteBackup)
			admin.GET("/data/log-stats", d.AdminLogStats)
			admin.GET("/data/audit-cleanup-preview", d.AdminAuditCleanupPreview)
			admin.POST("/data/logs/cleanup", d.AdminCleanupLogs)
			admin.PUT("/data/audit-policy", d.AdminUpdateAuditPolicy)
			admin.POST("/data/vacuum", d.AdminVacuum)
			admin.POST("/users", d.AdminCreateUser)
			admin.PUT("/users/:id", d.AdminUpdateUser)
			admin.DELETE("/users/:id", d.AdminDeleteUser)
			admin.POST("/users/:id/toggle", d.AdminToggleUser)
			admin.POST("/users/:id/reset-traffic", d.AdminResetUserTraffic)
			admin.POST("/users/:id/balance", d.AdminAdjustUserBalance)
			admin.GET("/users/:id/subscribe-token", d.AdminGetUserSubscribeToken)
			admin.POST("/users/:id/subscribe-token/reset", d.AdminResetUserSubscribeToken)
			admin.GET("/gift-cards", d.AdminGiftCards)
			admin.POST("/gift-cards", d.AdminBatchCreateGiftCards)
			admin.DELETE("/gift-cards/:id", d.AdminDeleteGiftCard)
			admin.DELETE("/gift-cards/:id/purge", d.AdminPurgeGiftCard)
			// 证书与 CA 根证书体系
			admin.GET("/ca-certs", d.AdminCACerts)
			admin.POST("/ca-certs", d.AdminCreateCACert)
			admin.POST("/ca-certs/generate", d.AdminGenerateCACert)
			admin.POST("/ca-certs/:id/issue", d.AdminIssueCertFromCA)
			admin.PUT("/ca-certs/:id", d.AdminUpdateCACert)
			admin.DELETE("/ca-certs/:id", d.AdminDeleteCACert)

			admin.GET("/certs", d.AdminCerts)
			admin.POST("/certs", d.AdminCreateCert)
			admin.POST("/certs/self-signed", d.AdminGenerateSelfSignedCert)
			admin.PUT("/certs/:id", d.AdminUpdateCert)
			admin.DELETE("/certs/:id", d.AdminDeleteCert)
			admin.GET("/permission-groups", d.AdminPermissionGroups)
			admin.POST("/permission-groups", d.AdminCreatePermissionGroup)
			admin.PUT("/permission-groups/order", d.AdminReorderPermissionGroups)
			admin.PUT("/permission-groups/:id", d.AdminUpdatePermissionGroup)
			admin.PUT("/permission-groups/:id/access-points", d.AdminSetPermissionGroupAccessPoints)
			// 订阅模板绑定：PUT 绑定模板（活引用），DELETE 转为自定义（空键）
			admin.PUT("/permission-groups/:id/sub-template", d.AdminBindPermissionGroupSubTemplate)
			admin.DELETE("/permission-groups/:id/sub-template", d.AdminClearPermissionGroupSubTemplate)
			admin.DELETE("/permission-groups/:id", d.AdminDeletePermissionGroup)
			admin.POST("/permission-groups/:id/preview-template", d.AdminPreviewPermissionGroupTemplate)
			admin.GET("/sub-templates", d.AdminListSubTemplates)
			admin.POST("/sub-templates", d.AdminCreateSubTemplate)
			admin.PUT("/sub-templates/:id", d.AdminUpdateSubTemplate)
			admin.DELETE("/sub-templates/:id", d.AdminDeleteSubTemplate)
			admin.GET("/access-points", d.AdminGetAccessPoints)
			admin.POST("/access-points", d.AdminCreateAccessPoint)
			admin.PUT("/access-points/:id", d.AdminUpdateAccessPoint)
			admin.PUT("/access-points/:id/target", d.AdminSetAccessPointTarget)
			admin.DELETE("/access-points/:id", d.AdminDeleteAccessPoint)
			admin.GET("/topology", d.AdminTopology)
			admin.GET("/topology-layout", d.AdminGetTopologyLayout)
			admin.PUT("/topology-layout", d.AdminSaveTopologyLayout)
			admin.GET("/notices", d.AdminListNotices)
			admin.POST("/notices", d.AdminCreateNotice)
			admin.PUT("/notices/order", d.AdminReorderNotices)
			admin.PUT("/notices/:id", d.AdminUpdateNotice)
			admin.DELETE("/notices/:id", d.AdminDeleteNotice)
			admin.POST("/notices/:id/toggle", d.AdminToggleNotice)

			// 管理员图床（列表、重命名与删除走常规 admin 链；上传单独走带 BodyLimit 的分组）
			admin.GET("/media", d.AdminListMedia)
			admin.PATCH("/media/:filename", d.AdminRenameMedia)
			admin.DELETE("/media/:filename", d.AdminDeleteMedia)
		}
	}

	// 图床上传：单图 5 MB + multipart 头部余量 1 MB，在 Audit 前限制请求体上限。
	mediaUpload := r.Group("/api/v1/admin/media", adminMiddleware(d, services.MediaMaxFileBytes+(1<<20))...)
	mediaUpload.POST("/upload", d.AdminUploadMedia)

	// 公开只读图床访问（严格白名单哈希文件名 + nosniff + sandbox CSP + 不可变长缓存）
	r.GET("/media/:filename", d.ServeMedia)
	// 公开站点品牌图标（当 DB 存储大体积 Base64 Logo/Favicon 时，自动转成内容哈希强缓存地址）
	r.GET("/site-assets/:name", d.ServeSiteAsset)
	r.HEAD("/site-assets/:name", d.ServeSiteAsset)

	// 备份上传：体积上限远高于 v1 的 10MB（备份可达数十 MB），故不挂在 v1 分组下，
	// 单独用同一套 admin 鉴权链 + 放大的 BodyLimit 注册（路径 /api/v1/admin/backup/upload）。
	upload := r.Group("/api/v1/admin/backup", adminMiddleware(d, backup.MaxUploadBytes)...)
	upload.POST("/upload", d.AdminUploadBackup)

	// registerAPI 不设 NoRoute：未匹配路径统一由 registerSPA 的 fallback 处理（守卫拒绝 API/WS 路径）
}

// adminMiddleware 管理端统一鉴权/审计链（含写限流）。
// bodyLimit > 0 时在 Audit 之前施加请求体上限：Audit 会 io.ReadAll 读取整个 body，
// 若顺序反过来（先 Audit 后 BodyLimit），放大后的上限对审计读取不生效，
// 管理员会话可造成内存放大（2026-10-28 审查 P3-2）。
func adminMiddleware(d *Deps, bodyLimit int64) []gin.HandlerFunc {
	handlers := []gin.HandlerFunc{
		middleware.AuthRequired(d.JWT, d.DB),
		middleware.RequireRole("admin"),
	}
	if bodyLimit > 0 {
		handlers = append(handlers, middleware.BodyLimit(bodyLimit))
	}
	return append(handlers,
		middleware.Audit(d.DB),
		middleware.RequirePwdChanged(d.DB),
		middleware.RateLimitWrite(120, time.Minute),
	)
}

// registerSPA 注册前端 SPA 静态托管与 history 路由 fallback。
// 未构建前端（开发由 vite dev server 承担）：明确提示而非白屏。
func registerSPA(r *gin.Engine, d *Deps) {
	registerSPADir(r, d, "web/dist")
}

func registerSPADir(r *gin.Engine, d *Deps, dist string) {
	if _, err := os.Stat(dist); err != nil {
		r.NoRoute(func(c *gin.Context) {
			util.Fail(c, http.StatusNotFound, "前端资源未构建，请先构建前端后重新部署")
		})
		return
	}

	// 带内容哈希的构建产物与自托管字体分片：统一托管并设置长期不可变强缓存；
	// 文件缺失时直接 404，绝不回落返回 index.html。
	serveStaticDir(r, "/assets", filepath.Join(dist, "assets"), immutableCacheControl)
	serveStaticDir(r, "/fonts", filepath.Join(dist, "fonts"), immutableCacheControl)

	robotsPath := filepath.Join(dist, "robots.txt")
	serveRobots := func(c *gin.Context) {
		c.Header("Cache-Control", "public, max-age=86400")
		if info, err := os.Stat(robotsPath); err == nil && !info.IsDir() {
			c.File(robotsPath)
			return
		}
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(defaultRobotsTxt))
	}
	r.GET("/robots.txt", serveRobots)
	r.HEAD("/robots.txt", serveRobots)

	indexHTML, _ := os.ReadFile(filepath.Join(dist, "index.html"))
	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		// 前缀守卫：未匹配的 API/WS/媒体/静态资源/探针路径绝不返回 index.html（防反代误分流或静态文件缺失落到 SPA fallback）
		if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/node/") ||
			strings.HasPrefix(p, "/media/") || strings.HasPrefix(p, "/site-assets/") ||
			strings.HasPrefix(p, "/assets/") || strings.HasPrefix(p, "/fonts/") ||
			p == "/healthz" || p == "/readyz" {
			util.Fail(c, http.StatusNotFound, "接口不存在")
			return
		}
		if len(indexHTML) == 0 {
			util.Fail(c, http.StatusNotFound, "前端资源未构建")
			return
		}
		// 站点设置注入（17 号 P0 ②）：app_name 替换静态 <title>（DB 优先，静态兜底）；
		// favicon → <link rel="icon">；全量 site 分组 → window.__PANEL_SETTINGS__（前端读取标题/LOGO/注册开关等）。
		site := map[string]string{}
		if d != nil && d.Site != nil {
			site = d.Site.SiteGroup()
		}
		html := injectSiteHead(string(indexHTML), site)
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(html))
	})
}

// compressibleStaticContentType 判断静态资源是否适合 gzip 压缩并返回规范 Content-Type；
// .woff2 / 图片等已压缩二进制返回 ("", false)，保持原样直出。
func compressibleStaticContentType(name string) (string, bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8", true
	case ".css":
		return "text/css; charset=utf-8", true
	case ".svg":
		return "image/svg+xml", true
	case ".json", ".map":
		return "application/json; charset=utf-8", true
	case ".html":
		return "text/html; charset=utf-8", true
	case ".txt":
		return "text/plain; charset=utf-8", true
	default:
		return "", false
	}
}

type cachedGzipEntry struct {
	data []byte
	etag string
}

// serveStaticDir 托管静态目录（支持 GET/HEAD），仅在文件存在且非目录时附加 Cache-Control；
// 对 ≥1 KiB 的文本静态资源（JS/CSS/SVG/JSON 等）在客户端支持 gzip 且非 Range 请求时自动按需压缩并内存缓存，
// 使直连 :18080 或反代未配压缩的部署也能获得与生产一致的传输体积；.woff2 等二进制直接走 http.ServeContent。
func serveStaticDir(r *gin.Engine, urlPrefix, fsDir, cacheControl string) {
	fs := http.Dir(fsDir)
	var gzCache sync.Map // key: rel|modUnixNano|size → *cachedGzipEntry

	handler := func(c *gin.Context) {
		rel := c.Param("filepath")
		f, err := fs.Open(rel)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		defer f.Close()

		info, err := f.Stat()
		if err != nil || info.IsDir() {
			c.Status(http.StatusNotFound)
			return
		}
		if cacheControl != "" {
			c.Header("Cache-Control", cacheControl)
		}

		if ct, compressible := compressibleStaticContentType(info.Name()); compressible {
			c.Header("Vary", "Accept-Encoding")
			if info.Size() >= 1024 &&
				c.GetHeader("Range") == "" &&
				strings.Contains(strings.ToLower(c.GetHeader("Accept-Encoding")), "gzip") {
				cacheKey := fmt.Sprintf("%s|%d|%d", rel, info.ModTime().UnixNano(), info.Size())
				var entry *cachedGzipEntry
				if v, ok := gzCache.Load(cacheKey); ok {
					entry = v.(*cachedGzipEntry)
				} else if raw, readErr := io.ReadAll(f); readErr == nil {
					var buf bytes.Buffer
					if gw, gzErr := gzip.NewWriterLevel(&buf, gzip.BestCompression); gzErr == nil {
						_, wErr := gw.Write(raw)
						cErr := gw.Close()
						if wErr == nil && cErr == nil && buf.Len() < len(raw) {
							entry = &cachedGzipEntry{
								data: buf.Bytes(),
								etag: fmt.Sprintf(`"%x-%x-gzip"`, info.ModTime().Unix(), info.Size()),
							}
							gzCache.Store(cacheKey, entry)
						}
					}
					if entry == nil {
						// 压缩未变小或异常，复位游标回落原文输出
						_, _ = f.Seek(0, io.SeekStart)
					}
				}
				if entry != nil {
					if ct == "" {
						ct = mime.TypeByExtension(filepath.Ext(info.Name()))
					}
					c.Header("Content-Encoding", "gzip")
					c.Header("ETag", entry.etag)
					c.Header("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))
					if inm := c.GetHeader("If-None-Match"); inm != "" && strings.Contains(inm, entry.etag) {
						c.Status(http.StatusNotModified)
						return
					}
					c.Header("Content-Type", ct)
					c.Header("Content-Length", strconv.Itoa(len(entry.data)))
					if c.Request.Method == http.MethodHead {
						c.Status(http.StatusOK)
						return
					}
					c.Status(http.StatusOK)
					_, _ = c.Writer.Write(entry.data)
					return
				}
			}
		}

		http.ServeContent(c.Writer, c.Request, info.Name(), info.ModTime(), f)
	}
	pattern := strings.TrimRight(urlPrefix, "/") + "/*filepath"
	r.GET(pattern, handler)
	r.HEAD(pattern, handler)
}

// injectSiteHead 向 index.html 注入站点设置：DB 配置的 app_name 替换静态 <title>
// （避免出现双 title——浏览器只取第一个，静态默认会永远盖过 DB 配置）；
// app_description 替换或插入 <meta name="description">；
// 公开白名单站点设置（不含订阅端点/UA 规则等内部信息）与 favicon 追加到 </head> 前。
func injectSiteHead(indexHTML string, site map[string]string) string {
	doc := indexHTML
	if title := site[services.SettingAppName]; title != "" {
		newTitle := "<title>" + html.EscapeString(title) + "</title>"
		if reTitle.MatchString(doc) {
			doc = reTitle.ReplaceAllString(doc, newTitle)
		} else {
			doc = strings.Replace(doc, "</head>", newTitle+"</head>", 1)
		}
	}
	if desc := strings.TrimSpace(site[services.SettingAppDesc]); desc != "" {
		newMeta := `<meta name="description" content="` + html.EscapeString(desc) + `">`
		if reMetaDescription.MatchString(doc) {
			doc = reMetaDescription.ReplaceAllString(doc, newMeta)
		} else {
			doc = strings.Replace(doc, "</head>", newMeta+"</head>", 1)
		}
	}
	head := ""
	pub := publicSiteSettings(site)
	if icon := pub[services.SettingFavicon]; icon != "" {
		head += `<link rel="icon" href="` + html.EscapeString(icon) + `">`
	}
	settingsJSON, _ := json.Marshal(pub)
	head += fmt.Sprintf("<script>window.__PANEL_SETTINGS__=%s</script>", settingsJSON)
	return strings.Replace(doc, "</head>", head+"</head>", 1)
}

// publicSiteSettings 公开站点设置白名单：仅品牌/展示/注册开关/条款/货币——订阅端点、
// UA 规则与拒绝码等内部信息不下发（与 PublicConfig 口径一致，防未登录探测订阅入口）。
// 大体积 Base64 Logo/Favicon 自动改写为带内容哈希的 /site-assets/ 强缓存地址，避免撑大首屏 HTML。
func publicSiteSettings(site map[string]string) map[string]string {
	out := make(map[string]string, 8)
	for _, k := range []string{
		services.SettingAppName, services.SettingAppDesc, services.SettingLogo,
		services.SettingFavicon, services.SettingTOSURL, services.SettingStopRegister,
		services.SettingCurrency, services.SettingCurrencySymbol,
	} {
		v := site[k]
		if k == services.SettingLogo {
			v = resolvePublicSiteAssetURL("logo", v)
		} else if k == services.SettingFavicon {
			v = resolvePublicSiteAssetURL("favicon", v)
		}
		out[k] = v
	}
	return out
}

// NewWSRouter 组装节点 WebSocket 网关（三端口模型下仅监听 app.ws_port）。
// 端口专用：任意路径都交给 WS 网关——对外路径（默认 /node/ws，或 config.yaml 的 app.ws_public_url
// 指定的任意路径/域名）由反代裁决后原样转发，本端口无需感知具体路径。
func NewWSRouter(d *Deps) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.NoRoute(d.Hub.ServeWS)
	return r
}
