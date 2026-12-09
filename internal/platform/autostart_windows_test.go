//go:build windows

package platform

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// 真实的注册表往返测试：默认跳过，避免每次 go test 都去动用户的开机自启项。
// 需要验证时：$env:DEVBOX_TEST_AUTOSTART=1; go test -run TestAutoStartRegistryRoundTrip ./internal/platform/
func TestAutoStartRegistryRoundTrip(t *testing.T) {
	if os.Getenv("DEVBOX_TEST_AUTOSTART") == "" {
		t.Skip("设置 DEVBOX_TEST_AUTOSTART=1 才写真实注册表")
	}

	// 无论断言是否失败，测试结束都清掉，避免留下副作用。
	t.Cleanup(func() { _ = setAutoStart(false) })

	if err := setAutoStart(true); err != nil {
		t.Fatalf("开启开机自启失败: %v", err)
	}
	on, err := autoStartEnabled()
	if err != nil {
		t.Fatalf("读取开机自启状态失败: %v", err)
	}
	if !on {
		t.Fatal("开启后状态仍是关闭")
	}

	key, err := registry.OpenKey(registry.CURRENT_USER, autoStartRunKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	value, _, err := key.GetStringValue(autoStartValue)
	key.Close()
	if err != nil {
		t.Fatalf("读不到 Run 项: %v", err)
	}
	if !strings.Contains(value, "--autostart") || !strings.HasPrefix(value, `"`) {
		t.Fatalf("Run 项内容不正确: %q", value)
	}

	if err := setAutoStart(false); err != nil {
		t.Fatalf("关闭开机自启失败: %v", err)
	}
	on, err = autoStartEnabled()
	if err != nil {
		t.Fatalf("再次读取状态失败: %v", err)
	}
	if on {
		t.Fatal("关闭后状态仍是开启")
	}
}
