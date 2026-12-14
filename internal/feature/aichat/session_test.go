package aichat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// sessionTestFeature 造一个落盘到临时目录的聊天页（有供应商、无网络）。
func sessionTestFeature(t *testing.T) (*Feature, core.Paths) {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	paths := core.Paths{Root: t.TempDir()}
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Slug: "p1", Name: "DeepSeek", Type: core.AIProtocolOpenAI,
		BaseURL: "https://api.example.com", KeyRef: "p1", Enabled: true,
		Models: []core.AIModel{{ID: "m1", Name: "M1"}},
	}}
	f := New(Deps{
		I18n:       i18n,
		Cfg:        cfg,
		SaveConfig: func() error { return nil },
		Paths:      paths,
	})
	f.loaded = true
	f.load()
	return f, paths
}

// JSONL 往返：消息、思考内容、工具调用都要原样回来。
func TestSessionJSONLRoundTrip(t *testing.T) {
	f, paths := sessionTestFeature(t)
	session := f.ensureSession()
	session.Title = "第一次对话"
	f.messages = []Message{
		{ID: "m1", Role: roleUser, Content: "你好"},
		{ID: "m2", Role: roleAssistant, Content: "你好呀", Reasoning: "先打个招呼",
			Calls: []ToolActivity{{ID: "c1", Name: "read_file", State: CallDone}}},
	}
	f.persistSession()

	loaded := loadSessions(paths)
	if len(loaded) != 1 {
		t.Fatalf("应有 1 条会话，实际 %d", len(loaded))
	}
	got := loaded[0]
	if got.Title != "第一次对话" || len(got.Messages) != 2 {
		t.Fatalf("会话内容不对: %+v", got)
	}
	if got.Messages[1].Reasoning != "先打个招呼" || len(got.Messages[1].Calls) != 1 {
		t.Fatalf("思考/工具调用没落盘: %+v", got.Messages[1])
	}
}

// 坏行只跳过：手改或写一半都不该把整份记录判死。
func TestSessionJSONLSkipsBrokenLines(t *testing.T) {
	_, paths := sessionTestFeature(t)
	path := sessionPath(paths)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{"id":"s1","title":"好的","messages":[{"id":"m1","role":"user","content":"hi"}]}` + "\n" +
		`{"id":"s2","title":"` + "\n" + // 半行
		"\n" +
		`{"id":"s3","title":"也行"}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := loadSessions(paths)
	if len(loaded) != 2 {
		t.Fatalf("坏行应跳过，实际 %d 条", len(loaded))
	}
}

// 新建会话要先把上一段存下来，再切换空白会话。
func TestNewSessionPersistsPrevious(t *testing.T) {
	f, paths := sessionTestFeature(t)
	first := f.ensureSession()
	first.Title = "旧会话"
	f.messages = []Message{{ID: "m1", Role: roleUser, Content: "旧消息"}}
	f.persistSession()

	f.newSession()
	if len(f.sessions) != 2 {
		t.Fatalf("应有 2 条会话，实际 %d", len(f.sessions))
	}
	if len(f.messages) != 0 {
		t.Fatalf("新会话应为空，实际 %d 条消息", len(f.messages))
	}
	// 列表选中态必须清掉，否则下一帧「选中即切换」会把旧会话点回来。
	if idx := f.sessList.Selected(); idx >= 0 {
		t.Fatalf("新建后不应保留列表选中项，实际 %d", idx)
	}
	loaded := loadSessions(paths)
	if len(loaded) != 2 {
		t.Fatalf("落盘应有 2 条，实际 %d", len(loaded))
	}
	found := false
	for _, session := range loaded {
		if session.Title == "旧会话" && len(session.Messages) == 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("上一段会话的内容没有落盘")
	}
}

// 删除当前会话要落到剩下最近的一条；删光则回空态。
func TestDeleteSessionFallsBack(t *testing.T) {
	f, paths := sessionTestFeature(t)
	f.ensureSession()
	f.messages = []Message{{ID: "m1", Role: roleUser, Content: "一"}}
	f.persistSession()
	f.newSession()
	f.messages = []Message{{ID: "m2", Role: roleUser, Content: "二"}}
	f.persistSession()
	if len(f.sessions) != 2 {
		t.Fatalf("应有 2 条会话，实际 %d", len(f.sessions))
	}

	active := f.sessionID
	f.deleteSession(active)
	if len(f.sessions) != 1 || f.sessionID == "" || f.sessionID == active {
		t.Fatalf("删除当前会话后应落到剩下的一条: %+v / %q", f.sessions, f.sessionID)
	}
	if len(loadSessions(paths)) != 1 {
		t.Fatalf("落盘应剩 1 条，实际 %d", len(loadSessions(paths)))
	}

	f.deleteSession(f.sessionID)
	if len(f.sessions) != 0 || f.sessionID != "" || len(f.messages) != 0 {
		t.Fatalf("删光后应回空态: %+v / %q", f.sessions, f.sessionID)
	}
	if len(loadSessions(paths)) != 0 {
		t.Fatal("删光后落盘应为空")
	}
}

// 会话标题取首条用户消息，超长截断、换行压平。
func TestSessionTitleOf(t *testing.T) {
	if got := sessionTitleOf("  你好\n世界  "); got != "你好 世界" {
		t.Fatalf("换行应压成空格: %q", got)
	}
	long := strings.Repeat("长", 40)
	got := sessionTitleOf(long)
	if !strings.HasSuffix(got, "…") || len([]rune(got)) != 25 {
		t.Fatalf("超长标题应截断到 24 字 + 省略号: %q", got)
	}
}

// 重新载入（模拟重启）：会话列表与消息都从磁盘恢复。
func TestLoadSessionListRestores(t *testing.T) {
	f, paths := sessionTestFeature(t)
	session := f.ensureSession()
	session.Title = "重启前的会话"
	f.messages = []Message{{ID: "m1", Role: roleUser, Content: "还记得吗"}}
	f.persistSession()

	reborn := New(Deps{
		I18n:       f.deps.I18n,
		Cfg:        f.deps.Cfg,
		SaveConfig: func() error { return nil },
		Paths:      paths,
	})
	reborn.loaded = true
	reborn.load()
	if len(reborn.sessions) != 1 || reborn.sessionID == "" {
		t.Fatalf("应恢复 1 条会话: %+v", reborn.sessions)
	}
	if len(reborn.messages) != 1 || reborn.messages[0].Content != "还记得吗" {
		t.Fatalf("消息没恢复: %+v", reborn.messages)
	}
}
