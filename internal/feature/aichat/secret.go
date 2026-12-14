package aichat

import (
	vivaapp "github.com/vivaui/viva/app"

	"github.com/xucux/devbox/internal/core"
)

// storeSecret 把供应商密钥写入系统密钥链。
func (f *Feature) storeSecret(p core.AIProvider, key string) error {
	account := keyAccount(p)
	if f.deps.StoreSecret != nil {
		return f.deps.StoreSecret(secretService, account, []byte(key))
	}
	return vivaapp.StoreSecret(secretService, account, []byte(key))
}

// loadSecret 读取供应商密钥；密钥不存在时返回空串而不报错。
func (f *Feature) loadSecret(p core.AIProvider) (string, error) {
	account := keyAccount(p)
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
		if err == vivaapp.ErrSecretNotFound {
			return "", nil
		}
		return "", err
	}
	return string(raw), nil
}

// deleteSecret 删除供应商密钥；不存在时不报错。
func (f *Feature) deleteSecret(p core.AIProvider) error {
	account := keyAccount(p)
	if f.deps.DeleteSecret != nil {
		return f.deps.DeleteSecret(secretService, account)
	}
	return vivaapp.DeleteSecret(secretService, account)
}

// MCP 请求头的凭据与 MCP 测试台共用同一条密钥链（服务名一致、账号口径由 core 推导），
// 所以同一个 server 在两个页面里改的是同一份凭据，不会出现「这边填了那边读不到」。
const mcpSecretService = "devbox.mcp"

// storeHeaderSecret 写入一条请求头的凭据。
func (f *Feature) storeHeaderSecret(rawURL, name, value string) error {
	account := core.MCPHeaderSecretAccount(rawURL, name)
	if f.deps.StoreSecret != nil {
		return f.deps.StoreSecret(mcpSecretService, account, []byte(value))
	}
	return vivaapp.StoreSecret(mcpSecretService, account, []byte(value))
}

// loadHeaderSecret 读取一条请求头的凭据；不存在时返回空串而不报错。
func (f *Feature) loadHeaderSecret(rawURL, name string) (string, error) {
	account := core.MCPHeaderSecretAccount(rawURL, name)
	var (
		raw []byte
		err error
	)
	if f.deps.LoadSecret != nil {
		raw, err = f.deps.LoadSecret(mcpSecretService, account)
	} else {
		raw, err = vivaapp.LoadSecret(mcpSecretService, account)
	}
	if err != nil {
		if err == vivaapp.ErrSecretNotFound {
			return "", nil
		}
		return "", err
	}
	return string(raw), nil
}

// deleteHeaderSecret 删除一条请求头的凭据；不存在时不报错。
func (f *Feature) deleteHeaderSecret(rawURL, name string) error {
	account := core.MCPHeaderSecretAccount(rawURL, name)
	if f.deps.DeleteSecret != nil {
		return f.deps.DeleteSecret(mcpSecretService, account)
	}
	return vivaapp.DeleteSecret(mcpSecretService, account)
}
