package translate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// memStore 是测试用的内存密钥链。
type memStore struct {
	m         map[string]string
	failStore bool
}

func newMemStore() *memStore { return &memStore{m: map[string]string{}} }

func (s *memStore) Store(account, value string) error {
	if s.failStore {
		return errors.New("keychain unavailable")
	}
	s.m[account] = value
	return nil
}

func (s *memStore) Load(account string) (string, error) { return s.m[account], nil }

func (s *memStore) Delete(account string) error { delete(s.m, account); return nil }

// 账户名是约定的一部分：改了名字等于把所有人的凭证弄丢。
func TestSecretAccountNames(t *testing.T) {
	if SecretService != "devbox-translate" {
		t.Fatalf("服务名变了: %q", SecretService)
	}
	want := map[string]string{
		accountAliyunKeyID:      "aliyun.accessKeyId",
		accountAliyunKeySecret:  "aliyun.accessKeySecret",
		accountTencentSecretID:  "tencent.secretId",
		accountTencentSecretKey: "tencent.secretKey",
		accountDeepLAuthKey:     "deepl.authKey",
	}
	for got, expect := range want {
		if got != expect {
			t.Fatalf("账户名 %q，期望 %q", got, expect)
		}
	}
}

// 弹窗只提交用户填过的字段：空字段不能把已有的那条密钥清掉。
func TestSaveCredentialKeepsOmittedFields(t *testing.T) {
	store := newMemStore()
	if err := SaveCredential(EngineAliyun, Credential{AccessKeyID: " id-1 ", AccessKeySecret: "secret-1"}, store); err != nil {
		t.Fatal(err)
	}
	if store.m[accountAliyunKeyID] != "id-1" {
		t.Fatalf("ID 未去空白后保存: %q", store.m[accountAliyunKeyID])
	}
	// 第二次只改 Secret。
	if err := SaveCredential(EngineAliyun, Credential{AccessKeySecret: "secret-2"}, store); err != nil {
		t.Fatal(err)
	}
	got, err := LoadCredential(EngineAliyun, store)
	if err != nil {
		t.Fatal(err)
	}
	if got.AccessKeyID != "id-1" || got.AccessKeySecret != "secret-2" {
		t.Fatalf("部分保存把旧值弄丢了: %+v", got)
	}
}

func TestCredentialPerEngine(t *testing.T) {
	store := newMemStore()
	if err := SaveCredential(EngineTencent, Credential{SecretID: "sid", SecretKey: "skey"}, store); err != nil {
		t.Fatal(err)
	}
	if err := SaveCredential(EngineDeepL, Credential{AuthKey: "auth"}, store); err != nil {
		t.Fatal(err)
	}

	tencent, err := LoadCredential(EngineTencent, store)
	if err != nil || tencent.SecretID != "sid" || tencent.SecretKey != "skey" {
		t.Fatalf("腾讯云凭证读取不对: %+v %v", tencent, err)
	}
	deepl, err := LoadCredential(EngineDeepL, store)
	if err != nil || deepl.AuthKey != "auth" {
		t.Fatalf("DeepL 凭证读取不对: %+v %v", deepl, err)
	}
	aliyun, err := LoadCredential(EngineAliyun, store)
	if err != nil || aliyun.AccessKeyID != "" {
		t.Fatalf("阿里云不该读到别人的凭证: %+v %v", aliyun, err)
	}
}

// 缺凭证时给出「未配置」，界面据此显示「去配置」而不是红字。
func TestBuildEngineNotConfigured(t *testing.T) {
	store := newMemStore()
	for _, id := range EngineIDs() {
		_, err := BuildEngine(core.TranslateEngine{ID: string(id)}, store, nil)
		if !IsNotConfigured(err) {
			t.Fatalf("%s 应判定为未配置: %v", id, err)
		}
		var ee *EngineError
		if !errors.As(err, &ee) || ee.Engine != id {
			t.Fatalf("%s 的错误没带引擎标识: %+v", id, err)
		}
	}
}

// 装配层把配置里的地域/套餐/域名透传给引擎，并从密钥链现读密钥。
func TestBuildEnginePassesConfig(t *testing.T) {
	store := newMemStore()
	if err := SaveCredential(EngineTencent, Credential{SecretID: "sid", SecretKey: "skey"}, store); err != nil {
		t.Fatal(err)
	}
	eng, err := BuildEngine(core.TranslateEngine{
		ID:     "tencent",
		Region: core.TranslateRegionShanghai,
	}, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if eng.ID() != EngineTencent || eng.Label() != "腾讯云翻译" {
		t.Fatalf("引擎装配不对: %s %s", eng.ID(), eng.Label())
	}
	te := eng.(*tencentEngine)
	if te.region != core.TranslateRegionShanghai || te.o.SecretID != "sid" {
		t.Fatalf("配置未透传: region=%q secret=%q", te.region, te.o.SecretID)
	}

	if err := SaveCredential(EngineDeepL, Credential{AuthKey: "abc:fx"}, store); err != nil {
		t.Fatal(err)
	}
	eng2, err := BuildEngine(core.TranslateEngine{ID: "deepl", Plan: "pro"}, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	de := eng2.(*deeplEngine)
	if de.base != deeplEndpoint {
		t.Fatalf("显式 Plan=pro 应覆盖 :fx 后缀: %q", de.base)
	}
}

// 密钥链写入失败要能上报，不能静默当成功。
func TestSaveCredentialReportsStoreFailure(t *testing.T) {
	store := newMemStore()
	store.failStore = true
	err := SaveCredential(EngineAliyun, Credential{AccessKeyID: "x"}, store)
	if err == nil {
		t.Fatal("密钥链失败应报错")
	}
}

// 错误文案：没 i18n 时用中文兜底，有 i18n 时走词典。
func TestErrorText(t *testing.T) {
	ee := deeplError(456, []byte(`{"message":"quota"}`))
	if got := ErrorText(nil, ee); !strings.Contains(got, "额度") {
		t.Fatalf("中文兜底不对: %q", got)
	}

	i18n, err := kit.NewI18n(kit.LangEN)
	if err != nil {
		t.Fatal(err)
	}
	if got := ErrorText(i18n, ee); !strings.Contains(got, "quota") {
		t.Fatalf("英文文案不对: %q", got)
	}
	if got := ErrorText(i18n, context.DeadlineExceeded); !strings.Contains(got, "timed out") {
		t.Fatalf("超时文案不对: %q", got)
	}
}

// 响应片段截断不能切坏 UTF-8（否则界面上会出现乱码方块）。
func TestTruncateDetailKeepsUTF8(t *testing.T) {
	long := strings.Repeat("翻", 400) // 1200 字节
	got := truncateDetail([]byte(long))
	if !utf8.ValidString(got) {
		t.Fatal("截断后不是合法 UTF-8")
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("截断标记丢失: %q", got[len(got)-10:])
	}
	if len(got) > 505 {
		t.Fatalf("截断后仍过长: %d 字节", len(got))
	}
}
