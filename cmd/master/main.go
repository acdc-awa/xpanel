// Xray 面板主控入口。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/alexedwards/argon2id"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/config"
	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/api"
	"github.com/acdc-awa/xpanel/internal/master/backup"
	"github.com/acdc-awa/xpanel/internal/master/billing"
	"github.com/acdc-awa/xpanel/internal/master/nodegate"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/master/store/gormstore"
	"github.com/acdc-awa/xpanel/internal/master/subscribe"
	"github.com/acdc-awa/xpanel/internal/master/xray"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/db"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// Version 面板版本（构建期 ldflags 注入：-X main.Version=<release tag>；未注入为 dev）。
var Version = "dev"

func main() {
	// 时间统一：进程本地时区固定为 UTC，使 time.Now()/GORM 自动时间戳全部以 UTC 落库，
	// 跨地域部署写出的绝对时刻一致；「今日/每日汇总/清理边界」等按天口径改由
	// services.BusinessLocation 依据设置里的业务时区计算，不依赖进程本地时区。
	time.Local = time.UTC

	cfgPath := flag.String("config", "configs/config.yaml", "配置文件路径")
	// 冒烟自检标志（面板内更新用）：update.go 以「-self-test」形态调用新下载二进制，
	// 这里必须注册为布尔标志，否则 flag 解析直接报「flag provided but not defined」退出 2，
	// 自更新会卡在自检一步永远无法替换（2026-08-31 实机定位）；位置参数形态亦保留兼容。
	selfTest := flag.Bool("self-test", false, "冒烟自检：加载配置后退出（面板内更新用）")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}
	// 可信反代网段：决定是否采信 X-Forwarded-For（限流/审计/人机验证的客户端 IP 来源）。
	// 无效条目直接拒绝启动——配置写错时静默退回 RemoteAddr 会让真实 IP 全部丢失，
	// 比启动失败更难排查；自检路径同样校验，确保坏配置在替换二进制前被拦下。
	if err := util.SetTrustedProxies(cfg.App.TrustedProxies); err != nil {
		log.Fatalf("app.trusted_proxies 配置无效: %v", err)
	}

	// 冒烟自检（面板内更新用）：仅验证配置可加载，退出码 0=通过。
	// 刻意不连库不带任何副作用——新二进制执行本检查时旧进程仍在运行，
	// 避免 SQLite 并发写与误锁；运行时风险由 entrypoint 失败回滚兜底。
	if *selfTest || (len(flag.Args()) > 0 && flag.Args()[0] == "self-test") {
		os.Exit(runSelfTest(*cfgPath))
	}

	// sqlite 需要保证数据目录存在
	if cfg.DB.Driver == "sqlite" {
		if dir := filepath.Dir(cfg.DB.DSN); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				log.Fatalf("创建数据目录失败: %v", err)
			}
		}
	}

	// 应用待处理的数据库恢复：面板内「恢复」会先落 <dsn>.restore-pending 标记并优雅退出，
	// 本进程在打开数据库之前完成文件替换，确保 SQLite 没有并发读者/写者。
	if cfg.DB.Driver == "sqlite" {
		if restored, rerr := backup.ApplyPendingRestore(cfg.DB.DSN); rerr != nil {
			log.Printf("待处理数据库恢复未应用（保留当前数据库）: %v", rerr)
		} else if restored {
			log.Printf("已应用待处理的数据库恢复（%s）", cfg.DB.DSN)
		}
	}

	database, err := db.Open(&cfg.DB)
	if err != nil {
		log.Fatalf("连接数据库失败: %v", err)
	}
	// 数据库协议版本护栏：库由更新版本面板迁移过（最低兼容版本高于本面板）时拒绝启动，
	// 防止「回滚到旧面板 + 新库」组合读错/写坏数据；全新库与版本号引入前的老库放行。
	if err := models.CheckSchemaCompat(database); err != nil {
		log.Fatalf("数据库兼容性检查失败: %v", err)
	}
	// 先落下最低兼容版本标记，再动结构（顺序不可颠倒）：该键是「旧面板读新库」的唯一拦截点，
	// 而面板内自更新失败时 entrypoint 会自动回滚旧二进制——标记若等到迁移跑完才写，
	// 回滚上来的旧面板会被放行，其 upsert 在新唯一索引上找不到冲突目标，流量写入全部硬失败。
	// 失败致命：写不上标记却继续改结构，等于关掉护栏再动手（见 models.DeclareSchemaMinCompatible）。
	if err := models.DeclareSchemaMinCompatible(database); err != nil {
		log.Fatalf("声明数据库最低兼容版本失败: %v", err)
	}
	if err := models.AutoMigrate(database); err != nil {
		log.Fatalf("数据库迁移失败: %v", err)
	}
	// 出站模型简化：旧版「外部代理节点」行（protocol + settings/stream）折叠为 outbound_json。
	// 数据迁移、幂等、旧面板兼容，不提升 schema 版本；单行坏数据只跳过不阻断启动。
	if err := services.MigrateLegacyProxyOutbounds(database); err != nil {
		log.Fatalf("出站模型迁移失败: %v", err)
	}
	// 模板库首次初始化：播种一份「极简基础模板」（settings 标记保证只跑一次，
	// 播种行与用户自建模板同权，可改名/删除且删除后不会重启复活）。失败不中止启动——
	// 模板库为空只影响管理端的新建起点，不影响订阅生成。
	if err := subscribe.SeedBuiltinSubTemplate(database); err != nil {
		log.Printf("播种模板库内置模板失败: %v", err)
	}
	// 老库存量日志一次性压缩迁移：节点 WS/cron/HTTP 均未启动，此处为独占写窗口，
	// 无并发写者竞态；幂等且可断点续跑（完成标记见 services.SettingLogsCompacted）。
	// 失败中止启动（合并 sum 守恒，重试安全），避免带病运行。
	if err := services.MigrateLegacyLogs(database, Version); err != nil {
		log.Fatalf("存量日志压缩迁移失败: %v", err)
	}
	// 服务器网卡流量分桶回填（schema v11）：表为空时用 node_reports 保留期内的累计字节补齐小时桶。
	// 必须在 NewHub 之前完成——回填与 Hub 的内存累计器共用基线，先回填才能无缝续算。
	if err := services.BackfillNICBuckets(database); err != nil {
		log.Fatalf("服务器网卡流量分桶回填失败: %v", err)
	}
	if err := models.RecordSchemaVersion(database, Version); err != nil {
		// 仅记日志：承重的 min_compatible 已在上方（迁移前）落下且失败致命，此处写的是
		// 「迁移已跑完」的最终状态与展示信息，失败不会打开护栏缺口。
		log.Printf("记录数据库 schema 版本失败: %v", err)
	}

	// 启动清零节点在线标记：进程崩溃/被杀退出时 unregister 不执行，DB 里的 status=1
	// 会永久残留（面板"永远在线"假象）。启动瞬间进程内必然没有任何节点连接，清零恒安全，
	// 节点重连后 ServeWS 会立即写回 1。
	if err := database.Model(&models.Server{}).Where("status = 1").Update("status", 0).Error; err != nil {
		log.Printf("重置节点在线状态失败: %v", err)
	}

	// Stage 8：仓储适配层——GORM 实现为默认适配器；更换数据库适配只需替换此处构造。
	billingStore := gormstore.NewBillingStore(database)

	// 支持 CLI 子命令（如 reset-admin）
	args := flag.Args()
	if len(args) > 0 && args[0] == "reset-admin" {
		handleResetAdmin(database, args[1:])
		return
	}

	// JWT Secret 安全自闭环：优先从 DB 获取，无则自动生成强随机密钥落库
	jwtSecret := ensureJWTSecret(database, cfg)
	jwtMgr := services.NewJWTManager(jwtSecret, cfg.JWT.AccessTTL, cfg.JWT.RefreshTTL)
	authSvc := &services.AuthService{
		DB:  database,
		JWT: jwtMgr,
	}

	ensureAdmin(database)
	ensureUserUUIDs(database)
	ensureServerDefaultOutbounds(database)

	trafficSvc := &services.TrafficService{DB: database}
	trafficSvc.StartDailyAgg(context.Background())
	trafficSvc.StartTrafficResetCron(context.Background())
	trafficSvc.StartRetentionCron(context.Background())
	orderSvc := billing.NewOrderService(billingStore)
	orderSvc.StartExpireCron(context.Background())
	// 订阅周期处置：到期自动续费/到期退订（每分钟）+ 流量耗尽自动续费（每 5 分钟）
	autoRenewSvc := billing.NewAutoRenewService(database, orderSvc)
	autoRenewSvc.StartCron(context.Background())
	services.StartUserNotificationCleanupCron(context.Background(), database)
	auditSvc := &services.AuditService{DB: database}

	// Stage 5：进程内同步事件总线（订阅者在 Publish 调用栈内执行，失败仅记日志）。
	eventBus := contracts.NewEventBus()
	orderSvc.Events = eventBus

	// 核心驱动注册表（Stage 4）：当前只注册 xray 一个驱动，取默认即可。
	// 驱动选择不走环境变量（配置唯一入口见 configs/config.yaml）。
	driverReg := contracts.NewDriverRegistry()
	driverReg.Register(xray.NewDriver())
	coreDriver := driverReg.Default()
	configSvc := &services.ConfigService{DB: database, Traffic: trafficSvc, Driver: coreDriver}
	siteSvc := services.NewSiteService(database)
	giftCardSvc := billing.NewGiftCardService(billingStore)
	billing.RegisterBuiltinPaymentProviders(orderSvc.Payments, orderSvc, giftCardSvc)
	hub := nodegate.NewHub(database, trafficSvc, configSvc)

	// 入站与通道生命周期变更（超额/到期自动关停、周期复原）→ 重新生成配置并即时下发
	trafficSvc.OnInboundLifecycleChanged = func(serverID uint64) {
		cfg, err := configSvc.Generate(serverID)
		if err != nil {
			log.Printf("[lifecycle] 重新生成服务器 %d 配置失败: %v", serverID, err)
			return
		}
		if err := configSvc.SavePending(serverID, cfg); err != nil {
			log.Printf("[lifecycle] 保存服务器 %d 待推送配置失败: %v", serverID, err)
			return
		}
		go hub.PushPending(serverID)
	}

	subscribeHubEvents(eventBus, hub)

	backupSvc, err := backup.New(cfg.DB.DSN, cfg.DB.Driver, cfg.Backup, auditSvc)
	if err != nil {
		log.Fatalf("初始化备份服务失败: %v", err)
	}
	backupCtx, backupCancel := context.WithCancel(context.Background())
	defer backupCancel()
	backupSvc.Start(backupCtx)
	if cfg.Backup.Enabled {
		log.Printf("备份服务已启用（schedule=%s, keep=%d, dir=%s）", cfg.Backup.Schedule, cfg.Backup.Keep, cfg.Backup.Dir)
	} else {
		log.Printf("备份服务已禁用（仅手动触发可用）")
	}

	if cfg.App.Env == "prod" {
		gin.SetMode(gin.ReleaseMode)
	}

	mediaDir := resolveMediaDir(cfg.DB.DSN)
	mediaSvc, err := services.NewMediaService(mediaDir)
	if err != nil {
		log.Fatalf("初始化图床服务失败: %v", err)
	}

	otpSvc := services.NewOTPService(database, cfg, jwtSecret)
	deps := &api.Deps{DB: database, Cfg: cfg, JWT: jwtMgr, Auth: authSvc, OTP: otpSvc, Hub: hub, Traffic: trafficSvc, Order: orderSvc, Audit: auditSvc, Config: configSvc, Site: siteSvc, GiftCard: giftCardSvc, Payments: orderSvc.Payments, Backup: backupSvc, Media: mediaSvc}
	api.PanelVersion = Version
	// 版本探测（面板/Agent 最新 release）：后台每 10 分钟一轮，请求路径只读缓存。
	// 探测会把「资产是否齐备」一并校验，避免在 release 资产上传完成前提示一个升不上去的版本。
	api.StartVersionProbe(context.Background(), deps)
	subServer := api.NewSubscribeServer(deps)
	deps.SubServer = subServer
	hub.CertPusher = deps.ReconcileServerCerts
	hub.CertSyncer = deps.EnsureConfigCerts
	hub.CertGC = deps.SyncServerCertsIfSynced
	hub.CAPusher = deps.PushPendingCAs

	// 三端口模型（2026-08-25 拍板）：面板（SPA+API 合并）/ 节点 WS 网关 / 订阅 各自独立监听，
	// 域名与路径分流由反代（Caddy）承担——每个端口只做自己的职责，程序内全部根路径语义。
	type listener struct {
		srv  *http.Server
		role string
	}
	listeners := []listener{
		{srv: &http.Server{Addr: fmt.Sprintf(":%d", cfg.App.Port), Handler: api.NewWebRouter(deps), ReadHeaderTimeout: 10 * time.Second}, role: "面板(SPA+API)"},
		{srv: &http.Server{Addr: fmt.Sprintf(":%d", cfg.App.WSPort), Handler: api.NewWSRouter(deps), ReadHeaderTimeout: 10 * time.Second}, role: "节点 WS 网关"},
	}
	if cfg.App.SubPort > 0 {
		if err := subServer.Start(cfg.App.SubPort); err != nil {
			log.Printf("启动订阅服务失败: %v", err)
		}
	} else {
		log.Printf("订阅服务已禁用（sub_port=0）")
	}

	// 容器形态：本版本已完成全部初始化并即将监听，视为「更新已确认」——
	// 清理更新待确认标记与回滚备份（master.prev / web.prev），此后 crash 由 entrypoint 直接拉起不再回滚。
	// 仅在自更新流程写入这些文件时执行清理；非容器形态下文件不存在，无副作用。
	cleanupUpdateMarker()

	var wg sync.WaitGroup
	for _, l := range listeners {
		l := l
		wg.Add(1)
		go func(l listener) {
			defer wg.Done()
			log.Printf("%s v%s 启动 - %s 监听 %s（env=%s, db=%s）", cfg.App.Name, Version, l.role, l.srv.Addr, cfg.App.Env, cfg.DB.Driver)
			if err := l.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Fatalf("%s（%s）启动失败: %v", l.role, l.srv.Addr, err)
			}
		}(l)
	}

	// 优雅关闭
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("收到退出信号，正在关闭…")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, l := range listeners {
		if err := l.srv.Shutdown(ctx); err != nil {
			log.Printf("%s（%s）关闭异常: %v", l.role, l.srv.Addr, err)
		}
	}
	_ = subServer.Shutdown(ctx)
	hub.Shutdown()
	wg.Wait()
	log.Println("已退出")
}

// subscribeHubEvents 绑定资金/订阅生命周期事件到节点网关（清理节流 + 热更新在线节点）。
func subscribeHubEvents(eventBus *contracts.EventBus, hub *nodegate.Hub) {
	if eventBus == nil || hub == nil {
		return
	}
	eventBus.Subscribe(contracts.EventOrderPaid, func(ctx context.Context, ev contracts.DomainEvent) error {
		if paid, ok := ev.(contracts.OrderPaidEvent); ok && paid.UserID > 0 {
			hub.ClearEnforcedThrottle(paid.UserID)
		}
		hub.SyncUsersToAll()
		return nil
	})
	eventBus.Subscribe(contracts.EventSubscriptionCleared, func(ctx context.Context, ev contracts.DomainEvent) error {
		if cleared, ok := ev.(contracts.SubscriptionClearedEvent); ok && len(cleared.UserIDs) > 0 {
			hub.ClearEnforcedThrottle(cleared.UserIDs...)
		}
		hub.SyncUsersToAll()
		return nil
	})
}

// cleanupUpdateMarker 清理容器自更新遗留的待确认标记与回滚备份
// （面板内更新 API 写入，见 internal/master/api/update.go；entrypoint 据此判定失败回滚）。
func cleanupUpdateMarker() {
	for _, p := range []string{"/app/.update-pending", "/app/master.prev", "/app/web.prev"} {
		if _, err := os.Stat(p); err == nil {
			log.Printf("清理更新确认标记/回滚备份: %s", p)
			_ = os.RemoveAll(p)
		}
	}
}

// runSelfTest 冒烟自检：加载配置并打印版本概要，返回退出码（0=通过）。
// 供面板内更新下载新二进制后先试跑（挡架构错误/损坏/配置兼容性），不连库无副作用。
func runSelfTest(cfgPath string) int {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "self-test 失败: %v\n", err)
		return 1
	}
	fmt.Printf("self-test OK: app=%s version=%s env=%s db=%s\n", cfg.App.Name, Version, cfg.App.Env, cfg.DB.Driver)
	return 0
}

// invalidJWTSecret 模板/示例中的占位值一律视为未配置（自动生成），杜绝弱密钥被采信。
// 2026-08-24：密钥不再写进 configs 模板（留空=首次自动生成落库），此处防御旧配置残留。
func invalidJWTSecret(v string) bool {
	switch strings.TrimSpace(v) {
	case "", "change-me-in-production-must-be-32-bytes", "dev-secret-change-in-production",
		"change-me-in-production-at-least-32-chars", "replace-with-openssl-rand-hex-32":
		return true
	}
	return false
}

// ensureJWTSecret 保证 JWT Secret 安全存在：
// 1. 若 settings 表已有 jwt_secret，优先使用；
// 2. 若无但 cfg.JWT.Secret 提供了显式非占位值，存入 DB 并使用；
// 3. 否则通过 crypto/rand 自动生成 64 字符安全随机 Hex 存入 DB。
func ensureJWTSecret(database *gorm.DB, cfg *config.Config) string {
	var s models.Setting
	if err := database.Where("`key` = ?", "jwt_secret").First(&s).Error; err == nil && strings.TrimSpace(s.Value) != "" {
		return strings.TrimSpace(s.Value)
	}

	secret := strings.TrimSpace(cfg.JWT.Secret)
	if invalidJWTSecret(secret) {
		secret = ""
	}
	if secret == "" {
		generated, err := util.RandomHex(32)
		if err == nil && generated != "" {
			secret = generated
		} else {
			secret = util.GenerateSecurePassword(32)
		}
	}

	setting := models.Setting{
		Key:   "jwt_secret",
		Value: secret,
	}
	_ = database.Save(&setting).Error
	return secret
}

// ensureAdmin 首次启动时创建初始管理员。
//
// 账密**不接受配置文件指定**（v5 起删除了 config 的 admin 段）：登录邮箱固定 admin@panel.local，
// 密码自动生成 16 位强随机串并在控制台高亮输出，首次登录强制改密。要改账号/密码，登录后台即可；
// 忘记密码用 reset-admin 子命令（它按 email 查库，不读配置）。
func ensureAdmin(database *gorm.DB) {
	var cnt int64
	if err := database.Model(&models.User{}).Where("role = ?", models.RoleAdmin).Count(&cnt).Error; err != nil {
		log.Fatalf("查询管理员失败: %v", err)
	}
	if cnt > 0 {
		return
	}

	email := "admin@panel.local"
	rawPassword := util.GenerateSecurePassword(16)

	hash, err := argon2id.CreateHash(rawPassword, argon2id.DefaultParams)
	if err != nil {
		log.Fatalf("生成管理员密码哈希失败: %v", err)
	}
	token, err := util.NewSubscribeToken()
	if err != nil {
		log.Fatalf("生成订阅 token 失败: %v", err)
	}
	uuid, err := util.NewUUID()
	if err != nil {
		log.Fatalf("生成管理员 UUID 失败: %v", err)
	}
	admin := &models.User{
		Email:             email,
		PasswordHash:      hash,
		Role:              models.RoleAdmin,
		Status:            models.StatusActive,
		SubscribeToken:    token,
		UUID:              uuid,
		TrafficCycleStart: models.TrafficCycleAlign(time.Now()),
		MustChangePwd:     true, // 首次必须改密
	}
	if err := database.Create(admin).Error; err != nil {
		log.Fatalf("创建初始管理员失败: %v", err)
	}

	printAdminInitCard(email, rawPassword)
}

func printAdminInitCard(email, password string) {
	fmt.Println()
	fmt.Println("==========================================================================")
	fmt.Println("                   XrayPanel 主控系统首次初始化成功                     ")
	fmt.Println("==========================================================================")
	fmt.Printf("   管理后台:       http://127.0.0.1:18080 (或您的反代域名)\n")
	fmt.Printf("   管理员账号:     %s\n", email)
	fmt.Printf("   初始管理员密码: %s\n", password)
	fmt.Println("--------------------------------------------------------------------------")
	fmt.Println("   初始随机密码仅在控制台显示一次，请妥善保存")
	fmt.Println("   首次登录后系统将强制要求修改密码。")
	fmt.Println("==========================================================================")
	fmt.Println()
}

// handleResetAdmin 执行 reset-admin CLI 子命令，重置管理员密码并递增 token_version 吊销旧会话。
func handleResetAdmin(database *gorm.DB, args []string) {
	resetFlags := flag.NewFlagSet("reset-admin", flag.ExitOnError)
	email := resetFlags.String("email", "", "指定重置的管理员邮箱（留空自动重置首个管理员）")
	newPassword := resetFlags.String("password", "", "指定新密码（留空自动生成 16 位强随机密码）")
	_ = resetFlags.Parse(args)

	var admin models.User
	query := database.Where("role = ?", models.RoleAdmin)
	if *email != "" {
		query = query.Where("email = ?", *email)
	}
	if err := query.First(&admin).Error; err != nil {
		fmt.Printf("[错误] 未找到管理员账户 (err=%v)\n", err)
		os.Exit(1)
	}

	finalPassword := strings.TrimSpace(*newPassword)
	isRandom := false
	if finalPassword == "" {
		finalPassword = util.GenerateSecurePassword(16)
		isRandom = true
	}

	hash, err := argon2id.CreateHash(finalPassword, argon2id.DefaultParams)
	if err != nil {
		fmt.Printf("[错误] 生成密码哈希失败: %v\n", err)
		os.Exit(1)
	}

	newTokenVersion := admin.TokenVersion + 1
	updates := map[string]any{
		"password_hash":   hash,
		"token_version":   newTokenVersion,
		"must_change_pwd": false,
	}
	if err := database.Model(&admin).Updates(updates).Error; err != nil {
		fmt.Printf("[错误] 更新数据库失败: %v\n", err)
		os.Exit(1)
	}

	fmt.Println()
	fmt.Println("==========================================================================")
	fmt.Println("                        管理员密码重置成功！                              ")
	fmt.Println("==========================================================================")
	fmt.Printf("   管理员账号:   %s\n", admin.Email)
	fmt.Printf("   新密码:       %s\n", finalPassword)
	fmt.Printf("   会话安全:     已递增 token_version 至 %d，所有旧登录 Token 已全部失效\n", newTokenVersion)
	fmt.Println("--------------------------------------------------------------------------")
	if isRandom {
		fmt.Println("   [提示] 请复制新密码并在登录后妥善保管。")
	}
	fmt.Println("==========================================================================")
	fmt.Println()
}

// ensureUserUUIDs 为历史用户补全 UUID（升级迁移）。
func ensureUserUUIDs(database *gorm.DB) {
	var users []models.User
	if err := database.Where("uuid = ? OR uuid IS NULL", "").Find(&users).Error; err != nil {
		log.Printf("查询缺 UUID 用户失败: %v", err)
		return
	}
	for _, u := range users {
		uuid, err := util.NewUUID()
		if err != nil {
			continue
		}
		if err := database.Model(&u).Update("uuid", uuid).Error; err != nil {
			log.Printf("补全用户 %s UUID 失败: %v", u.Email, err)
		}
	}
	if len(users) > 0 {
		log.Printf("已为 %d 个用户补全 UUID", len(users))
	}
}

// ensureServerDefaultOutbounds 为所有服务器确保存在 direct 与 blocked 内置出站（升级迁移与去重）。
func ensureServerDefaultOutbounds(database *gorm.DB) {
	var servers []models.Server
	if err := database.Find(&servers).Error; err != nil {
		return
	}
	for _, s := range servers {
		api.EnsureDefaultServerOutbounds(database, s.ID)
	}
}

// resolveMediaDir 基于数据库路径推导图床落盘目录（默认 data/media，复用 docker-compose ./data 挂载）。
func resolveMediaDir(dsn string) string {
	cleaned := strings.TrimSpace(dsn)
	if cleaned == "" || strings.HasPrefix(cleaned, ":") || strings.HasPrefix(cleaned, "file:") {
		return filepath.Join("data", "media")
	}
	dir := filepath.Dir(cleaned)
	if dir == "" || dir == "." {
		return filepath.Join("data", "media")
	}
	return filepath.Join(dir, "media")
}
