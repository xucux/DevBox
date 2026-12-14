package aichat

import (
	"testing"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// newProviderTestFeature 造一个能编辑供应商的页面（不联网、不落盘）。
func newProviderTestFeature(t *testing.T) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Slug: "deepseek", Name: "DeepSeek", Type: core.AIProtocolOpenAI,
		BaseURL: "https://api.deepseek.com", KeyRef: "deepseek", Enabled: true,
		Models: []core.AIModel{{ID: "deepseek-chat", ContextMax: 65536, Temperature: 0.5}},
	}}
	f := New(Deps{
		I18n:         i18n,
		Cfg:          cfg,
		SaveConfig:   func() error { return nil },
		LoadSecret:   func(string, string) ([]byte, error) { return nil, nil },
		StoreSecret:  func(string, string, []byte) error { return nil },
		DeleteSecret: func(string, string) error { return nil },
	})
	f.loaded = true
	f.load()
	f.selID = "p1"
	f.syncForm()
	return f
}

// 密钥输入框绑 ui.Field 后，保存读的必须是编辑器里的值（而不是上一帧的缓存）。
//
// 铁律 14 同类坑：绑 *string 时框架在声明那一刻才把编辑器写回字符串；
// 绑 Field 时 Text() 读的就是编辑器，所以 keyText 能拿到刚输入的文本。
func TestProviderKeyFieldSavesVisibleText(t *testing.T) {
	f := newProviderTestFeature(t)
	f.setKeyText("sk-typed-now")
	if got := f.keyText(); got != "sk-typed-now" {
		t.Fatalf("keyText = %q", got)
	}
	// 切供应商/保存后要清空并复位可见性（不该留着明文）。
	f.setKeyText("")
	if f.keyText() != "" {
		t.Fatal("setKeyText(\"\") 应清空输入框")
	}
	if f.keyVisible {
		t.Fatal("复位文本时应同时关掉明文显示")
	}
}

// 密钥默认隐藏，切换后保留已输入的文本（Field 绑的是同一个编辑器）。
func TestProviderKeyVisibilityKeepsText(t *testing.T) {
	f := newProviderTestFeature(t)
	f.setKeyText("sk-keep-me")
	if f.keyVisible {
		t.Fatal("默认应隐藏")
	}
	f.keyVisible = true
	if got := f.keyText(); got != "sk-keep-me" {
		t.Fatalf("切换可见性不该丢文本: %q", got)
	}
	// 切换供应商：明文必须关掉，否则下一个供应商的界面会以明文开始。
	f.syncForm()
	if f.keyVisible {
		t.Fatal("切换供应商后应复位为隐藏")
	}
}

// 已保存的密钥平时不回填，点「显示明文」时才从密钥链读出来。
func TestProviderRevealLoadsSavedKey(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Slug: "deepseek", Name: "DeepSeek", Type: core.AIProtocolOpenAI,
		BaseURL: "https://api.deepseek.com", KeyRef: "deepseek", Enabled: true,
	}}
	f := New(Deps{
		I18n: i18n, Cfg: cfg,
		SaveConfig:   func() error { return nil },
		LoadSecret:   func(string, string) ([]byte, error) { return []byte(" sk-stored "), nil },
		StoreSecret:  func(string, string, []byte) error { return nil },
		DeleteSecret: func(string, string) error { return nil },
	})
	f.loaded = true
	f.load()
	f.selID = "p1"
	f.syncForm()
	if got := f.keyText(); got != "" {
		t.Fatalf("平时不该把明文摆进输入框: %q", got)
	}
	f.toggleKeyVisible()
	if !f.keyVisible {
		t.Fatal("第一次点应切到显示明文")
	}
	if got := f.keyText(); got != "sk-stored" {
		t.Fatalf("显示明文应读出密钥链里的值: %q", got)
	}
	if !f.keyState["p1"] {
		t.Fatal("读出密钥后应同步「已保存」状态")
	}
	// 再点一次只切回隐藏，不丢文本（Secure 由界面层按 keyVisible 重设）。
	f.toggleKeyVisible()
	if f.keyVisible {
		t.Fatal("第二次点应切回隐藏")
	}
	if got := f.keyText(); got != "sk-stored" {
		t.Fatalf("隐藏明文不该清空文本: %q", got)
	}
}

// 全选/取消全选只作用于当前搜出来的、且本地还没有的模型。
func TestPickAllRemoteModels(t *testing.T) {
	f := newProviderTestFeature(t)
	f.remoteModels = []core.AIModel{
		{ID: "deepseek-chat"}, // 本地已有（newProviderTestFeature 的夹具里带着）
		{ID: "deepseek-reasoner"},
		{ID: "gpt-4o"},
	}
	f.pickAllRemoteModels(true)
	if f.remotePick["deepseek-chat"] {
		t.Fatal("「已在列表」的不该被勾选")
	}
	if !f.remotePick["deepseek-reasoner"] || !f.remotePick["gpt-4o"] {
		t.Fatal("全选应勾上本地还没有的模型")
	}
	// 搜索后取消全选：只清掉看得见的行，别的保留。
	f.remoteQuery = "gpt"
	f.pickAllRemoteModels(false)
	if f.remotePick["gpt-4o"] {
		t.Fatal("取消全选应清掉当前可见的行")
	}
	if !f.remotePick["deepseek-reasoner"] {
		t.Fatal("搜不到的行不该被清掉")
	}
}

// 远端模型合并：走 aiagent.MergeModels 的同一套规则，且已存在的不会被重复添加。
func TestAddPickedModelsMergesDraft(t *testing.T) {
	f := newProviderTestFeature(t)
	f.remoteModels = []core.AIModel{
		{ID: "deepseek-chat", Name: "DeepSeek Chat"}, // 本地已有
		{ID: "deepseek-reasoner", Name: "DeepSeek Reasoner"},
	}
	// 默认勾选「本地还没有的」。
	f.remotePick = map[string]bool{"deepseek-chat": true, "deepseek-reasoner": true}
	f.addPickedModels()

	if len(f.form.Models) != 2 {
		t.Fatalf("应合并为 2 个，实际 %d: %+v", len(f.form.Models), f.form.Models)
	}
	// 已有的那个必须保留本地元信息（用户调过的 ContextMax/Temperature 不能被冲掉）。
	if f.form.Models[0].ContextMax != 65536 || f.form.Models[0].Temperature != 0.5 {
		t.Fatalf("同 ID 应保留本地元信息: %+v", f.form.Models[0])
	}
	if f.form.Models[1].ID != "deepseek-reasoner" {
		t.Fatalf("新增模型不对: %+v", f.form.Models[1])
	}
	if f.remoteOpen {
		t.Fatal("添加后应关掉选择框")
	}
}

// 搜索过滤：多关键词全部命中，且忽略大小写。
func TestRemoteModelsFiltered(t *testing.T) {
	f := newProviderTestFeature(t)
	f.remoteModels = []core.AIModel{
		{ID: "gpt-4o", Name: "GPT-4o"},
		{ID: "gpt-4o-mini", Name: "GPT-4o mini"},
		{ID: "deepseek-chat", Name: "DeepSeek Chat"},
	}
	if got := f.remoteModelsFiltered(); len(got) != 3 {
		t.Fatalf("空查询应返回全部，实际 %d", len(got))
	}
	f.remoteQuery = "GPT MINI"
	got := f.remoteModelsFiltered()
	if len(got) != 1 || got[0].ID != "gpt-4o-mini" {
		t.Fatalf("多关键词应全部命中: %+v", got)
	}
	f.remoteQuery = "deepseek"
	if got := f.remoteModelsFiltered(); len(got) != 1 {
		t.Fatalf("按名字/ID 都应能搜到: %+v", got)
	}
}

// 已存在的模型不能被勾选（勾了也不该重复加）。
func TestPickedRemoteModelsSkipsExisting(t *testing.T) {
	f := newProviderTestFeature(t)
	f.remoteModels = []core.AIModel{{ID: "deepseek-chat"}, {ID: "new-one"}}
	f.remotePick = map[string]bool{"deepseek-chat": true, "new-one": true}
	picked := f.pickedRemoteModels()
	if len(picked) != 1 || picked[0].ID != "new-one" {
		t.Fatalf("只应返回本地没有的: %+v", picked)
	}
	// 合并本身也要去重（大小写/空白不同视为同一个）。
	merged, added := aiagent.MergeModels(f.form.Models, []core.AIModel{{ID: " DEEPSEEK-CHAT "}})
	if added != 0 || len(merged) != 1 {
		t.Fatalf("大小写/空白不同应视为已存在: added=%d %+v", added, merged)
	}
}
