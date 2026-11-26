package nodegate

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/models"
)

// stubSyncConfigService 用于 SyncUsers 并发与节流测试的轻量 ConfigService 桩。
type stubSyncConfigService struct {
	getValidUsers func(serverID uint64) (map[string][]protocol.User, error)
}

func (s *stubSyncConfigService) Generate(uint64) (string, error)               { return "", nil }
func (s *stubSyncConfigService) Preview(uint64, *models.Inbound) (string, error) { return "", nil }
func (s *stubSyncConfigService) GetPending(uint64) (*models.PendingConfig, error) {
	return nil, nil
}
func (s *stubSyncConfigService) GetValidUsers(serverID uint64) (map[string][]protocol.User, error) {
	if s.getValidUsers != nil {
		return s.getValidUsers(serverID)
	}
	return map[string][]protocol.User{}, nil
}
func (s *stubSyncConfigService) MarkPushedIfSame(uint64, string) (bool, error) { return true, nil }
func (s *stubSyncConfigService) PreviewUsers(*models.Inbound) []protocol.User  { return nil }
func (s *stubSyncConfigService) SavePending(uint64, string) error              { return nil }
func (s *stubSyncConfigService) SavePendingIfSame(uint64, string, string) (bool, error) {
	return true, nil
}
func (s *stubSyncConfigService) AppliedTags(uint64) (map[string]bool, bool) { return nil, false }
func (s *stubSyncConfigService) SyncedConfig(uint64) (string, bool)         { return "", false }
func (s *stubSyncConfigService) AppliedConfig(uint64) string                { return "" }
func (s *stubSyncConfigService) MarkApplied(uint64, string) error           { return nil }
func (s *stubSyncConfigService) MarkAppliedIfSame(uint64, string, string) (bool, error) {
	return true, nil
}

// stubSyncTrafficService 用于 handleTrafficReport 违规处置测试的 TrafficService 桩。
type stubSyncTrafficService struct {
	saveFn         func(tr protocol.TrafficReportPayload, serverID uint64) ([]uint64, error)
	findViolatorsFn func(userIDs []uint64) ([]uint64, error)
}

func (s *stubSyncTrafficService) Save(tr protocol.TrafficReportPayload, serverID uint64) ([]uint64, error) {
	if s.saveFn != nil {
		return s.saveFn(tr, serverID)
	}
	return nil, nil
}
func (s *stubSyncTrafficService) FindViolators(userIDs []uint64) ([]uint64, error) {
	if s.findViolatorsFn != nil {
		return s.findViolatorsFn(userIDs)
	}
	return nil, nil
}
func (s *stubSyncTrafficService) UserBilled(uint64) (int64, int64, error) { return 0, 0, nil }
func (s *stubSyncTrafficService) UsersBilled([]uint64) (map[uint64][2]int64, error) {
	return nil, nil
}

// attachSyncResponder 启动测试连接的消息应答协程（按 ok 控制 SyncUsers 回执成功/失败）。
func attachSyncResponder(h *Hub, conn *Conn, ok bool, onSync func(serverID uint64)) {
	go func() {
		for {
			select {
			case data := <-conn.Send:
				msg, err := protocol.Decode(data)
				if err != nil || msg.Type != protocol.MsgSyncUsers {
					continue
				}
				if onSync != nil {
					onSync(conn.ServerID)
				}
				res := protocol.ResultPayload{OK: ok}
				if !ok {
					res.Error = "mock sync failure"
				}
				raw, _ := json.Marshal(res)
				h.handleResult(&protocol.Message{Type: protocol.MsgResult, ID: msg.ID, Payload: raw})
			case <-conn.done:
				return
			}
		}
	}()
}

// TestSyncUsersSerializesPerServer 验证 SyncUsers 按 serverID 串行化执行，
// 同节点并发调用不会重叠（防旧快照覆盖新快照），且不同节点互不阻塞。
func TestSyncUsersSerializesPerServer(t *testing.T) {
	h := newTestHub(t)

	srv1InFlight := atomic.Int32{}
	srv1MaxInFlight := atomic.Int32{}
	srv1FirstStarted := make(chan struct{}, 1)
	srv1FirstRelease := make(chan struct{})
	srv1Calls := atomic.Int32{}

	h.Config = &stubSyncConfigService{
		getValidUsers: func(serverID uint64) (map[string][]protocol.User, error) {
			if serverID == 1 {
				cur := srv1InFlight.Add(1)
				for {
					prev := srv1MaxInFlight.Load()
					if cur <= prev || srv1MaxInFlight.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer srv1InFlight.Add(-1)
				if srv1Calls.Add(1) == 1 {
					srv1FirstStarted <- struct{}{}
					<-srv1FirstRelease
				}
			}
			return map[string][]protocol.User{"vless-in": {}}, nil
		},
	}

	c1 := newTestConn(1)
	c2 := newTestConn(2)
	h.mu.Lock()
	h.conns[1] = c1
	h.conns[2] = c2
	h.mu.Unlock()
	attachSyncResponder(h, c1, true, nil)
	attachSyncResponder(h, c2, true, nil)

	var wg sync.WaitGroup
	errs := make(chan error, 3)

	wg.Add(1)
	go func() {
		defer wg.Done()
		errs <- h.SyncUsers(1)
	}()

	<-srv1FirstStarted

	// 节点 1 第二次同步应被节点级锁阻塞，直到第一次完成
	secondDone := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(secondDone)
		errs <- h.SyncUsers(1)
	}()

	// 节点 2 的同步不应被节点 1 的锁阻塞
	srv2Done := make(chan error, 1)
	go func() {
		srv2Done <- h.SyncUsers(2)
	}()
	select {
	case err := <-srv2Done:
		if err != nil {
			t.Fatalf("server 2 SyncUsers failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server 2 SyncUsers blocked by server 1 lock")
	}

	// 在第一次释放前，第二次 SyncUsers(1) 不应进入 GetValidUsers 也不能提前返回
	time.Sleep(30 * time.Millisecond)
	if srv1Calls.Load() != 1 {
		t.Fatalf("server 1 GetValidUsers calls while locked = %d, want 1", srv1Calls.Load())
	}
	select {
	case <-secondDone:
		t.Fatal("second SyncUsers(1) finished before first released")
	default:
	}

	close(srv1FirstRelease)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("SyncUsers error: %v", err)
		}
	}
	if srv1MaxInFlight.Load() != 1 {
		t.Fatalf("server 1 max concurrent SyncUsers = %d, want 1", srv1MaxInFlight.Load())
	}
}

// TestEnforcedThrottleConstantAndFailureDoesNotRecord 验证：
// 1. enforcedThrottle 为 30s；
// 2. SyncUsersToAll 任一在线节点失败时不写入 enforcedAt，下一次上报不被节流；
// 3. 全部在线节点同步成功后才记录 enforcedAt，30s 内不再重复触发。
func TestEnforcedThrottleConstantAndFailureDoesNotRecord(t *testing.T) {
	if enforcedThrottle != 30*time.Second {
		t.Fatalf("enforcedThrottle = %v, want 30s", enforcedThrottle)
	}

	h := newTestHub(t)
	h.Config = &stubSyncConfigService{}
	h.Traffic = &stubSyncTrafficService{
		saveFn: func(protocol.TrafficReportPayload, uint64) ([]uint64, error) {
			return []uint64{42}, nil
		},
		findViolatorsFn: func([]uint64) ([]uint64, error) {
			return []uint64{42}, nil
		},
	}

	c1 := newTestConn(1)
	c2 := newTestConn(2)
	h.mu.Lock()
	h.conns[1] = c1
	h.conns[2] = c2
	h.mu.Unlock()

	var syncCount atomic.Int32
	var c2ShouldOK atomic.Bool
	c2ShouldOK.Store(false)

	attachSyncResponder(h, c1, true, func(uint64) { syncCount.Add(1) })
	go func() {
		for {
			select {
			case data := <-c2.Send:
				msg, err := protocol.Decode(data)
				if err != nil || msg.Type != protocol.MsgSyncUsers {
					continue
				}
				syncCount.Add(1)
				res := protocol.ResultPayload{OK: c2ShouldOK.Load()}
				if !res.OK {
					res.Error = "node 2 sync failed"
				}
				raw, _ := json.Marshal(res)
				h.handleResult(&protocol.Message{Type: protocol.MsgResult, ID: msg.ID, Payload: raw})
			case <-c2.done:
				return
			}
		}
	}()

	msg := mustMessage(t, protocol.MsgTrafficReport, protocol.TrafficReportPayload{
		Period:  "2026-11-26T00:00:00Z",
		Entries: []protocol.TrafficEntry{{UserID: 42, UpBytes: 100}},
	})

	// 第 1 次上报：节点 2 失败 → 同步等待完成后不应记录 enforcedAt[42]
	h.handleTrafficReport(c1, msg)
	deadline := time.Now().Add(2 * time.Second)
	for syncCount.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if syncCount.Load() != 2 {
		t.Fatalf("first report sync count = %d, want 2", syncCount.Load())
	}
	time.Sleep(30 * time.Millisecond)
	h.enforcedMu.Lock()
	_, recordedAfterFail := h.enforcedAt[42]
	h.enforcedMu.Unlock()
	if recordedAfterFail {
		t.Fatal("enforcedAt[42] should NOT be recorded when SyncUsersToAll had failures")
	}

	// 第 2 次上报（让节点 2 成功）：因上次失败未记录节流，本次应立即重试并成功记录
	c2ShouldOK.Store(true)
	h.handleTrafficReport(c1, msg)
	deadline = time.Now().Add(2 * time.Second)
	for syncCount.Load() < 4 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if syncCount.Load() != 4 {
		t.Fatalf("second report sync count = %d, want 4 (retry not throttled after failure)", syncCount.Load())
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.enforcedMu.Lock()
		_, ok := h.enforcedAt[42]
		h.enforcedMu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.enforcedMu.Lock()
	_, recordedAfterOK := h.enforcedAt[42]
	h.enforcedMu.Unlock()
	if !recordedAfterOK {
		t.Fatal("enforcedAt[42] should be recorded after all online nodes synced successfully")
	}

	// 第 3 次上报（30s 内）：应被节流拦截，不触发 SyncUsers
	h.handleTrafficReport(c1, msg)
	time.Sleep(50 * time.Millisecond)
	if syncCount.Load() != 4 {
		t.Fatalf("third report within 30s should be throttled, sync count = %d, want 4", syncCount.Load())
	}
}

// TestEnforcedThrottleWindowAndClear 验证 30s 窗口过期与 ClearEnforcedThrottle 清理逻辑。
func TestEnforcedThrottleWindowAndClear(t *testing.T) {
	h := newTestHub(t)
	h.Config = &stubSyncConfigService{}
	h.Traffic = &stubSyncTrafficService{
		saveFn: func(protocol.TrafficReportPayload, uint64) ([]uint64, error) {
			return []uint64{77}, nil
		},
		findViolatorsFn: func([]uint64) ([]uint64, error) {
			return []uint64{77}, nil
		},
	}

	c1 := newTestConn(1)
	h.mu.Lock()
	h.conns[1] = c1
	h.mu.Unlock()
	var syncCount atomic.Int32
	attachSyncResponder(h, c1, true, func(uint64) { syncCount.Add(1) })

	msg := mustMessage(t, protocol.MsgTrafficReport, protocol.TrafficReportPayload{
		Period:  "2026-11-26T00:00:00Z",
		Entries: []protocol.TrafficEntry{{UserID: 77, UpBytes: 100}},
	})

	// 1. 记录时间距今 10 秒（< 30s）→ 节流生效，不触发
	h.enforcedMu.Lock()
	h.enforcedAt[77] = time.Now().Add(-10 * time.Second)
	h.enforcedMu.Unlock()
	h.handleTrafficReport(c1, msg)
	time.Sleep(40 * time.Millisecond)
	if syncCount.Load() != 0 {
		t.Fatalf("within 30s should be throttled, got syncCount=%d", syncCount.Load())
	}

	// 2. ClearEnforcedThrottle(77) 清理后 → 立即放行触发
	h.ClearEnforcedThrottle(77)
	h.handleTrafficReport(c1, msg)
	deadline := time.Now().Add(2 * time.Second)
	for syncCount.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if syncCount.Load() != 1 {
		t.Fatalf("after ClearEnforcedThrottle should trigger sync immediately, got syncCount=%d", syncCount.Load())
	}

	// 3. 记录时间超过 30s → 节流过期，再次放行触发
	h.enforcedMu.Lock()
	h.enforcedAt[77] = time.Now().Add(-31 * time.Second)
	h.enforcedMu.Unlock()
	h.handleTrafficReport(c1, msg)
	deadline = time.Now().Add(2 * time.Second)
	for syncCount.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if syncCount.Load() != 2 {
		t.Fatalf("after 30s throttle window expired should trigger sync, got syncCount=%d", syncCount.Load())
	}
}
