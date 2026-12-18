package main

import (
	"runtime/debug"
	"testing"
)

// TestApplyMemoryLimit 守住「默认设 300MB，用户显式设了 GOMEMLIMIT 时不覆盖」。
func TestApplyMemoryLimit(t *testing.T) {
	previous := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(previous) })

	t.Run("未设环境变量时用默认上限", func(t *testing.T) {
		t.Setenv("GOMEMLIMIT", "")
		debug.SetMemoryLimit(-1) // 恢复为不限制，避免上一条用例残留
		applyMemoryLimit()
		if got := debug.SetMemoryLimit(-1); got != memoryLimitBytes {
			t.Fatalf("memory limit = %d, want %d", got, memoryLimitBytes)
		}
	})

	t.Run("用户显式设置时不覆盖", func(t *testing.T) {
		t.Setenv("GOMEMLIMIT", "1GiB")
		before := debug.SetMemoryLimit(-1)
		applyMemoryLimit()
		if got := debug.SetMemoryLimit(-1); got != before {
			t.Fatalf("memory limit changed: %d -> %d", before, got)
		}
	})
}
