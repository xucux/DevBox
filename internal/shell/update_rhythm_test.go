package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"testing"
	"time"
)

// 静默检查的节奏写死在常量里：启动后 3 秒首次、网络不通隔 30 秒重试、
// 每轮最多 3 次（含首次）、之后每 3 小时一轮。
func TestAutoUpdateRhythmDefaults(t *testing.T) {
	cases := []struct {
		name string
		got  any
		want any
	}{
		{"首次延迟", autoUpdateCheckDelay, 3 * time.Second},
		{"重试延迟", autoUpdateRetryDelay, 30 * time.Second},
		{"最多尝试次数", autoUpdateMaxAttempts, 3},
		{"轮询间隔", autoUpdateEvery, 3 * time.Hour},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %v，期望 %v", tc.name, tc.got, tc.want)
		}
	}
}

// isNetworkError 只认传输层错误：url.Error 包着任何东西都不算，
// 要看它底层是什么（重定向到非 HTTPS、验签失败都不该触发重试）。
func TestIsNetworkError(t *testing.T) {
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("network is unreachable")}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"超时", fmt.Errorf("拉取更新信息失败：%w", &url.Error{Op: "Get", URL: "https://example", Err: context.DeadlineExceeded}), true},
		{"断网", fmt.Errorf("拉取更新信息失败：%w", &url.Error{Op: "Get", URL: "https://example", Err: dialErr}), true},
		{"DNS 失败", &net.DNSError{Err: "no such host", Name: "github.com"}, true},
		{"读到一半断开", fmt.Errorf("读取更新信息失败：%w", io.ErrUnexpectedEOF), true},
		{"验签失败", fmt.Errorf("更新包签名校验失败：%w", errors.New("签名对不上")), false},
		{"重定向到非 HTTPS", &url.Error{Op: "Get", URL: "http://example", Err: errors.New("更新地址必须使用 HTTPS")}, false},
		{"HTTP 状态码", errors.New("拉取 https://example/latest.json 失败：502 Bad Gateway"), false},
	}
	for _, tc := range cases {
		if got := isNetworkError(tc.err); got != tc.want {
			t.Errorf("%s: isNetworkError = %v，期望 %v", tc.name, got, tc.want)
		}
	}
}
