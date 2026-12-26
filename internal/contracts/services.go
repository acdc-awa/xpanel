package contracts

import (
	"context"
	"io"
	"time"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/models"
)

// Token 类型
const (
	TokenAccess  = "access"
	TokenRefresh = "refresh"
)

// JWTClaims JWT 载荷的纯数据契约。
type JWTClaims struct {
	UserID  uint64
	Role    string
	Type    string // access | refresh
	Version uint32 // token_version（会话吊销）
	TwoFA   bool   // 已通过 2FA
	Pending bool   // 2FA 待验证临时 access
}

// RegisterRequest 注册请求（纯数据契约，供 AuthService/API 共用）。
type RegisterRequest struct {
	Email          string `json:"email" binding:"required,email,max=128"`
	Password       string `json:"password" binding:"required,min=8,max=72"`
	InviteCode     string `json:"invite_code" binding:"required"`
	TurnstileToken string `json:"turnstile_token"`
}

// BackupInfo 备份文件元信息。
type BackupInfo struct {
	File      string    `json:"file"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// JWTManager JWT 签发与校验接口。
type JWTManager interface {
	Generate(userID uint64, role, typ string, version uint32) (string, error)
	GeneratePending2FA(userID uint64, role string, version uint32) (string, error)
	GenerateVerified(userID uint64, role string, version uint32) (string, error)
	Parse(token string) (*JWTClaims, error)
}

// AuthService 认证/用户身份服务接口。
type AuthService interface {
	AdminSetPassword(ctx context.Context, userID uint64, newPwd string) error
	ChangePassword(ctx context.Context, userID uint64, oldPwd, newPwd string) error
	ForgotPassword(ctx context.Context, email string) (bool, error)
	IssueTokens(user *models.User) (access, refresh string, err error)
	Login(ctx context.Context, email, password, clientIP string) (*models.User, error)
	Refresh(ctx context.Context, refreshToken string) (string, error)
	Register(ctx context.Context, req *RegisterRequest) (*models.User, error)
	ResetSubscribeToken(ctx context.Context, userID uint64) (token string, newUUID string, err error)
	VerifyPassword(userID uint64, password string) (bool, error)
}

// OTPService 两步验证服务接口。
type OTPService interface {
	Confirm(userID uint64, secret, code string) (backupCodes []string, err error)
	Disable(userID uint64) error
	ResetPassword(ctx context.Context, email, code, newPwd string) error
	Setup(userID uint64, email string) (secret, otpauthURL string, err error)
	VerifyBackupCode(user *models.User, code string) error
	VerifyCode(user *models.User, code string) error
	VerifyCodeOrBackup(user *models.User, code string) error
}

// TrafficService 流量统计服务接口。
type TrafficService interface {
	// Save 落库一帧流量上报，返回本次投递涉及的用户 ID（供事件驱动超额处置）。
	Save(tr protocol.TrafficReportPayload, serverID uint64) (reportedUserIDs []uint64, err error)
	// FindViolators 判定给定用户中已违规的（过期或流量超额），口径与 filterValidUsers 快照语义一致。
	FindViolators(userIDs []uint64) ([]uint64, error)
	// UserBilled 已用流量（计费口径，原始字节 × 落库时入站倍率）：
	// 全部「已用/剩余额度」展示（管理端用户列表 + 用户侧主页 + Subscription-Userinfo）
	// 与配额判定（节点摘除/403 门/自动续费触发）唯一口径；真实流量统计走
	// dashboard/入站计数的 SQL 聚合（原始口径），不经过本方法。
	UserBilled(userID uint64) (up, down int64, err error)
	// UsersBilled 批量查询一组用户当前账期内已按倍率折算的用量（字节，计费口径），避免列表页 N+1。
	UsersBilled(userIDs []uint64) (map[uint64][2]int64, error)
}

// OrderService 订单/余额支付服务接口。
type OrderService interface {
	ListByUser(userID uint64) ([]models.Order, error)
	ListByUserPaged(userID uint64, page, size int) ([]models.Order, int64, error)
	PayWithBalance(userID, planID uint64) (*models.Order, error)
	CreateOrder(userID, planID uint64, replacePending bool) (*models.Order, error)
	CreateRechargeOrder(userID uint64, channel string, amountCents int64, replacePending bool) (*models.Order, error)
	UpdateOrderPaymentInfo(orderID uint64, method, channel, tradeNo, payPayload string) error
	CompleteRechargeOrder(orderNo, channel, tradeNo string, paidAmountCents int64) (*models.Order, bool, error)
	GetOrder(userID uint64, orderNo string) (*models.Order, error)
	PayOrderWithBalance(userID uint64, orderNo string) (*models.Order, error)
	CancelOrder(userID uint64, orderNo string) (*models.Order, error)
	AdminCancelOrder(orderNo string) (*models.Order, error)
}

// AuditEvent 一条手动打点的审计事件（用户侧登录/注册/改密等）。
// 管理端写操作由中间件统一记录，不走这里。
type AuditEvent struct {
	OperatorType string // admin / user / system
	OperatorID   uint64
	OperatorName string // 留空时按 OperatorID 回查 users.email
	Action       string
	TargetType   string // 留空时按 action 前缀推导
	TargetID     uint64
	TargetName   string
	Status       int // HTTP 状态码；0 表示不适用
	Message      string
	Extra        map[string]any
	IP           string
}

// AuditService 审计日志服务接口。
type AuditService interface {
	Log(opType string, opID uint64, action, detail, ip string)
	LogEvent(ev AuditEvent)
}

// ConfigService 配置生成与待推送服务接口。
type ConfigService interface {
	Generate(serverID uint64) (string, error)
	// Preview 按库内拓扑 + 未落库表单入站生成预览配置（form 为 nil 时等价纯库内预览）。
	Preview(serverID uint64, form *models.Inbound) (string, error)
	GetPending(serverID uint64) (*models.PendingConfig, error)
	GetValidUsers(serverID uint64) (map[string][]protocol.User, error)
	MarkPushedIfSame(id uint64, configJSON string) (bool, error)
	// PreviewUsers 预览用：入站注入用户列表由启用接入点白名单派生（未落库新入站返回空）。
	PreviewUsers(inb *models.Inbound) []protocol.User
	SavePending(serverID uint64, configJSON string) error
	// SavePendingIfSame 内容 CAS：仅当待推内容仍是 expected 时替换为 fresh
	// （推送前重算用户集与并发编辑互不覆盖）。
	SavePendingIfSame(serverID uint64, expected, fresh string) (bool, error)
	// AppliedTags 已生效结构 S_a 的入站 tag 集合（热更只按它下发，见不变量 I3）；
	// ok=false 表示主控不知道 S_a（无待推送行 / 仍是 pending），调用方不得据此过滤。
	AppliedTags(serverID uint64) (map[string]bool, bool)
	// SyncedConfig 节点处于 SYNCED 时返回现场生成的整份配置（= materialize(S_a,U)），
	// 供热更顺带落盘（不变量 I2）；ok=false 表示有待生效结构，不得附带配置。
	SyncedConfig(serverID uint64) (string, bool)
	// AppliedConfig 主控记录的「节点磁盘上应有的内容」（空 = 无记录）。
	AppliedConfig(serverID uint64) string
	// MarkApplied 记下节点磁盘上现在应有的内容（冷推成功 / 热更落盘成功），供面板对账。
	MarkApplied(serverID uint64, configJSON string) error
	// MarkAppliedIfSame 带 CAS 校验记下节点磁盘内容，防止并发乱序覆盖较新的磁盘记录。
	MarkAppliedIfSame(serverID uint64, expected, configJSON string) (bool, error)
}

// SiteService 站点设置服务接口（四端口拆分后无 web_base）。
type SiteService interface {
	SetSiteGroup(vals map[string]string) error
	SiteGroup() map[string]string
}

// GiftCardService 礼品卡/余额账户服务接口。
type GiftCardService interface {
	AdminAdjustBalance(adminID, targetUserID uint64, deltaCents int64, remark string) (int64, error)
	BatchGenerate(adminID uint64, count int, name string, faceValueCents int64, expiresAt *time.Time) ([]models.GiftCard, error)
	Disable(cardID uint64) error
	Purge(cardID uint64) error
	ListBalanceLogs(userID uint64, page, size int) ([]models.BalanceLog, int64, error)
	ListCards(page, size int, status, search, name, usedBy string) ([]models.GiftCard, int64, error)
	Redeem(userID uint64, code string) (*models.GiftCard, int64, error)
	RedeemWithOrder(userID uint64, code string) (*models.GiftCard, *models.Order, int64, error)
}

// BackupService 备份服务接口。
type BackupService interface {
	Snapshot() (BackupInfo, error)
	List() ([]BackupInfo, error)
	OpenFile(name string) (string, error)
	Delete(name string) error
	// Upload 校验上传的 .db 备份文件并落入备份目录。
	Upload(r io.Reader, size int64) (BackupInfo, error)
	// ScheduleRestore 安排一次数据库恢复，返回恢复前自动生成的安全快照。
	ScheduleRestore(name string) (BackupInfo, error)
}
