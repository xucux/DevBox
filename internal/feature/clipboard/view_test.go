package clipboard

import (
	"fmt"
	"testing"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// newFeature 造一个只依赖内存库的页面，用于验证「哪些内容不该收录」。
func newFeature(t *testing.T) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(nil, 100)
	if err != nil {
		t.Fatalf("打开仅内存历史失败: %v", err)
	}
	return New(Deps{Store: store, I18n: i18n, MaxTextBytes: 1024 * 1024})
}

func textSnapshot(text, source string) snapshot {
	return snapshot{
		Kind: KindText, Text: text, Preview: previewText(text),
		Hash: hashBytes([]byte(text)), Size: len(text), Source: source,
	}
}

func TestPausedSkipsCapture(t *testing.T) {
	f := newFeature(t)
	f.Apply(core.ClipboardConfig{MaxEntries: 100, Paused: true})
	f.apply(textSnapshot("paused copy", ""), true)
	if f.deps.Store.Count() != 0 {
		t.Fatalf("暂停时不应收录，得到 %d 条", f.deps.Store.Count())
	}

	f.Apply(core.ClipboardConfig{MaxEntries: 100, Paused: false})
	f.apply(textSnapshot("resumed copy", ""), true)
	if f.deps.Store.Count() != 1 {
		t.Fatalf("恢复后应收录，得到 %d 条", f.deps.Store.Count())
	}
}

func TestIgnoredAppSkipsCapture(t *testing.T) {
	f := newFeature(t)
	f.Apply(core.ClipboardConfig{MaxEntries: 100, IgnoreApps: []string{"KeePass.exe"}})

	f.apply(textSnapshot("from keepass", "KEEPASS.EXE"), true)
	if f.deps.Store.Count() != 0 {
		t.Fatalf("被忽略的应用不应收录，得到 %d 条", f.deps.Store.Count())
	}

	f.apply(textSnapshot("from browser", "chrome.exe"), true)
	if f.deps.Store.Count() != 1 {
		t.Fatalf("其它应用应照常收录，得到 %d 条", f.deps.Store.Count())
	}
}

func TestSkipSecretsOnlyWhenEnabled(t *testing.T) {
	const pem = "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----"

	f := newFeature(t)
	f.apply(textSnapshot(pem, ""), true)
	if f.deps.Store.Count() != 1 {
		t.Fatalf("默认不过滤敏感内容，应收录 1 条，得到 %d", f.deps.Store.Count())
	}

	f2 := newFeature(t)
	f2.Apply(core.ClipboardConfig{MaxEntries: 100, SkipSecrets: true})
	f2.apply(textSnapshot(pem, ""), true)
	if f2.deps.Store.Count() != 0 {
		t.Fatalf("开启后私钥不应收录，得到 %d 条", f2.deps.Store.Count())
	}
	f2.apply(textSnapshot("正常的一段说明文字", ""), true)
	if f2.deps.Store.Count() != 1 {
		t.Fatalf("普通文本应照常收录，得到 %d 条", f2.deps.Store.Count())
	}
}

func TestApplyTrimsImmediately(t *testing.T) {
	f := newFeature(t)
	// 配置下限是 50（WithDefaults 会兜住更小的值），所以准备 55 条再收到 50。
	for i := 0; i < 55; i++ {
		f.apply(textSnapshot(fmt.Sprintf("item %02d", i), ""), true)
	}
	if got := f.deps.Store.Count(); got != 55 {
		t.Fatalf("准备 55 条，得到 %d", got)
	}
	f.Apply(core.ClipboardConfig{MaxEntries: 50})
	if got := f.deps.Store.Count(); got != 50 {
		t.Fatalf("调低上限后应立即裁剪到 50 条，得到 %d", got)
	}
}
