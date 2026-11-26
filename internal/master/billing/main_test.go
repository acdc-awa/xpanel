package billing

import (
	"os"
	"testing"
	"time"
)

// TestMain 与 cmd/master/main.go 保持一致：测试进程同样把本地时区固定为 UTC，
// 确保 SQLite 带偏移时间戳比较与生产环境完全一致。
func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}
