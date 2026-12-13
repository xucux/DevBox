package translate

import (
	"errors"
	"fmt"
	"strings"

	vivaapp "github.com/vivaui/viva/app"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// SecretService 是密钥链里的服务名；同服务的 account 见下面的常量。
const SecretService = "devbox-translate"

// 账户名统一 <engine>.<field>，field 用厂商文档里的叫法。
//
// 阿里云与腾讯云都是「两个密钥」；DeepL 只有一个。
const (
	accountAliyunKeyID      = "aliyun.accessKeyId"
	accountAliyunKeySecret  = "aliyun.accessKeySecret"
	accountTencentSecretID  = "tencent.secretId"
	accountTencentSecretKey = "tencent.secretKey"
	accountDeepLAuthKey     = "deepl.authKey"
)

// SecretStore 是密钥读写的最小接口；生产用 Keychain，测试用内存实现。
type SecretStore interface {
	Store(account, value string) error
	Load(account string) (string, error)
	Delete(account string) error
}

// Keychain 用系统密钥链保存凭证（Windows 凭据管理器 / macOS 钥匙串 / Linux Secret Service）。
type Keychain struct{}

// Store 写入一条密钥。
func (Keychain) Store(account, value string) error {
	return vivaapp.StoreSecret(SecretService, account, []byte(value))
}

// Load 读一条密钥；不存在时返回空串而不是错误（「未配置」是正常状态）。
func (Keychain) Load(account string) (string, error) {
	raw, err := vivaapp.LoadSecret(SecretService, account)
	if errors.Is(err, vivaapp.ErrSecretNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// Delete 删除一条密钥；不存在时视为成功。
func (Keychain) Delete(account string) error {
	err := vivaapp.DeleteSecret(SecretService, account)
	if errors.Is(err, vivaapp.ErrSecretNotFound) {
		return nil
	}
	return err
}

// Credential 是凭证弹窗里的一组值。
//
// 空字段表示「这次不改」：弹窗只提交用户填过的字段，避免把没显示出来的那条密钥清空。
type Credential struct {
	AccessKeyID     string
	AccessKeySecret string
	SecretID        string
	SecretKey       string
	AuthKey         string
}

// LoadCredential 读某个引擎的凭证；没配过的字段是空串。
func LoadCredential(id EngineID, store SecretStore) (Credential, error) {
	if store == nil {
		store = Keychain{}
	}
	var (
		c   Credential
		err error
	)
	read := func(account string, dst *string) {
		if err != nil {
			return
		}
		*dst, err = store.Load(account)
	}
	switch NormalizeEngineID(string(id)) {
	case EngineTencent:
		read(accountTencentSecretID, &c.SecretID)
		read(accountTencentSecretKey, &c.SecretKey)
	case EngineDeepL:
		read(accountDeepLAuthKey, &c.AuthKey)
	default:
		read(accountAliyunKeyID, &c.AccessKeyID)
		read(accountAliyunKeySecret, &c.AccessKeySecret)
	}
	if err != nil {
		return Credential{}, err
	}
	return c, nil
}

// SaveCredential 写入某个引擎的凭证；空字段跳过（保留原值）。
func SaveCredential(id EngineID, c Credential, store SecretStore) error {
	if store == nil {
		store = Keychain{}
	}
	type pair struct{ account, value string }
	var pairs []pair
	switch NormalizeEngineID(string(id)) {
	case EngineTencent:
		pairs = []pair{
			{accountTencentSecretID, strings.TrimSpace(c.SecretID)},
			{accountTencentSecretKey, strings.TrimSpace(c.SecretKey)},
		}
	case EngineDeepL:
		pairs = []pair{{accountDeepLAuthKey, strings.TrimSpace(c.AuthKey)}}
	default:
		pairs = []pair{
			{accountAliyunKeyID, strings.TrimSpace(c.AccessKeyID)},
			{accountAliyunKeySecret, strings.TrimSpace(c.AccessKeySecret)},
		}
	}
	for _, p := range pairs {
		if p.value == "" {
			continue
		}
		if err := store.Store(p.account, p.value); err != nil {
			return fmt.Errorf("保存密钥失败: %w", err)
		}
	}
	return nil
}

// BuildEngine 按配置装配一个引擎实例。
//
// 密钥从密钥链现读：配置里只有 KeyRef，改凭证后重新装配即生效，不需要重启。
// 缺凭证时返回 notConfiguredError，界面据此显示「去配置」而不是红字报错。
func BuildEngine(cfg core.TranslateEngine, store SecretStore, i18n *kit.I18n) (Engine, error) {
	if store == nil {
		store = Keychain{}
	}
	id := NormalizeEngineID(cfg.ID)
	cred, err := LoadCredential(id, store)
	if err != nil {
		return nil, err
	}
	switch id {
	case EngineTencent:
		if cred.SecretID == "" || cred.SecretKey == "" {
			return nil, notConfiguredError(id)
		}
		return NewTencent(TencentOptions{
			SecretID:  cred.SecretID,
			SecretKey: cred.SecretKey,
			Region:    cfg.Region,
			Endpoint:  cfg.Endpoint,
			I18n:      i18n,
		}), nil
	case EngineDeepL:
		if cred.AuthKey == "" {
			return nil, notConfiguredError(id)
		}
		return NewDeepL(DeepLOptions{
			AuthKey:  cred.AuthKey,
			Plan:     cfg.Plan,
			Endpoint: cfg.Endpoint,
			I18n:     i18n,
		}), nil
	}
	if cred.AccessKeyID == "" || cred.AccessKeySecret == "" {
		return nil, notConfiguredError(id)
	}
	return NewAliyun(AliyunOptions{
		AccessKeyID:     cred.AccessKeyID,
		AccessKeySecret: cred.AccessKeySecret,
		Endpoint:        cfg.Endpoint,
		I18n:            i18n,
	}), nil
}
