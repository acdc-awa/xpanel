// Package api 承载 HTTP 路由与 handler。
package api

import (
	"sync"

	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/config"
	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/nodegate"
	"github.com/acdc-awa/xpanel/internal/master/services"
)

// Deps 集中注入 handler 依赖。
type Deps struct {
	DB        *gorm.DB
	Cfg       *config.Config
	JWT       contracts.JWTManager
	Auth      contracts.AuthService
	OTP       contracts.OTPService
	Hub       *nodegate.Hub
	Traffic   contracts.TrafficService
	Order     contracts.OrderService
	Audit     contracts.AuditService
	Config    contracts.ConfigService
	Site      contracts.SiteService
	GiftCard  contracts.GiftCardService
	Payments  *contracts.PaymentRegistry
	Backup    contracts.BackupService
	Media     *services.MediaService
	SubServer *SubscribeServer

	orderPayLocks [64]sync.Mutex
}

// lockOrderPay 按订单号分片加锁，序列化同一笔订单的并发支付发起请求。
func (d *Deps) lockOrderPay(orderNo string) func() {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(orderNo); i++ {
		h ^= uint64(orderNo[i])
		h *= 1099511628211
	}
	mu := &d.orderPayLocks[h%uint64(len(d.orderPayLocks))]
	mu.Lock()
	return mu.Unlock
}

// audit 记录一条审计事件（Audit 未注入时静默跳过，便于测试与精简部署）。
func (d *Deps) audit(ev contracts.AuditEvent) {
	if d.Audit == nil {
		return
	}
	d.Audit.LogEvent(ev)
}
