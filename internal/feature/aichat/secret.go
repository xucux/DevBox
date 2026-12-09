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
