package mcp

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"strings"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/xucux/devbox/internal/mcpkit"
)

// 自定义请求头里的凭据不进 config.json（计划 §4.4）：
// 名字像凭据的头（Authorization / *-Token / *-Key / Cookie …）的值存系统密钥链，
// 配置里只留头名；界面上打码成 ••••••，要改就整段重填。
const (
	secretService = "devbox.mcp"
	maskedValue   = "••••••"
)

// headerSecretAccount 是密钥链账号：URL 的 sha1 + 头名。
//
// 用 sha1 只是要一个定长、与 URL 一一对应的串（不是安全哈希用途）；
// 带 URL 是为了同一个头名在不同服务器上互不覆盖。
func headerSecretAccount(rawURL, name string) string {
	sum := sha1.Sum([]byte(strings.TrimSpace(rawURL)))
	return hex.EncodeToString(sum[:]) + "/" + strings.ToLower(strings.TrimSpace(name))
}

// storeHeaderSecret 写一个头的凭据。
func (f *Feature) storeHeaderSecret(rawURL, name, value string) error {
	account := headerSecretAccount(rawURL, name)
	if f.deps.StoreSecret != nil {
		return f.deps.StoreSecret(secretService, account, []byte(value))
	}
	return vivaapp.StoreSecret(secretService, account, []byte(value))
}

// loadHeaderSecret 读一个头的凭据；不存在时返回空串而不报错。
func (f *Feature) loadHeaderSecret(rawURL, name string) (string, error) {
	account := headerSecretAccount(rawURL, name)
	var (
		raw []byte
		err error
	)
	if f.deps.LoadSecret != nil {
		raw, err = f.deps.LoadSecret(secretService, account)
	} else {
		raw, err = vivaapp.LoadSecret(secretService, account)
	}
	if err != nil {
		if errors.Is(err, vivaapp.ErrSecretNotFound) {
			return "", nil
		}
		return "", err
	}
	return string(raw), nil
}

// resolveHeaders 把界面上的「Key: Value」文本变成真正发出去的头。
//
//   - 凭据头的值被打码或留空 → 从密钥链取（界面上看不到明文）；
//   - 凭据头填了明文 → 顺手写进密钥链，配置里不落明文；
//   - 非凭据头原样发送。
func (f *Feature) resolveHeaders(rawURL, text string) []mcpkit.Header {
	headers := parseHeaderLines(text)
	for i := range headers {
		header := &headers[i]
		if !mcpkit.IsSecretName(header.Name) {
			continue
		}
		if header.Value == "" || header.Value == maskedValue || strings.HasPrefix(header.Value, "••") {
			if value, err := f.loadHeaderSecret(rawURL, header.Name); err == nil {
				header.Value = value
			}
			continue
		}
		_ = f.storeHeaderSecret(rawURL, header.Name, header.Value)
	}
	return headers
}

// maskedHeaderValue 是回填配置时给凭据头的显示值。
func maskedHeaderValue(name, value string) string {
	if mcpkit.IsSecretName(name) {
		return ""
	}
	return value
}
