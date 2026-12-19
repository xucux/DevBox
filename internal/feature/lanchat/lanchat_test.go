package lanchat

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

// TestStartBootsEngineOnlyWhenEnabled 守住「默认启用 + 启动即起引擎」这个入口：
// 引擎不再等页面首次绘制，开关状态完全由配置决定（D-27）。
func TestStartBootsEngineOnlyWhenEnabled(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		enabled := enabled
		t.Run(fmt.Sprintf("enabled=%v", enabled), func(t *testing.T) {
			root := t.TempDir()
			db, err := corestore.Open(filepath.Join(root, "lanchat.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })

			cfg := DefaultConfig()
			cfg.Enabled = enabled
			cfg.TCPPort = freeTCPPort(t)
			cfg.UDPPort = freeUDPPort(t)
			if err := SaveConfig(root, cfg); err != nil {
				t.Fatal(err)
			}

			i18n, err := kit.NewI18n(kit.LangZH)
			if err != nil {
				t.Fatal(err)
			}
			feature := New(Deps{I18n: i18n, Paths: core.Paths{Root: root}, DB: db})
			t.Cleanup(feature.Close)

			feature.Start()
			if started := feature.currentEngine() != nil; started != enabled {
				t.Fatalf("engine started = %v, want %v", started, enabled)
			}
			// 重复调用（启动 + 首次绘制页面）不应再来一遍 bootstrap。
			feature.Start()
		})
	}
}

func TestNodeIDFromMachine(t *testing.T) {
	id := nodeIDFromMachine("ABCD-1234")
	if len(id) != 16 {
		t.Fatalf("node id length = %d, want 16", len(id))
	}
	if id != nodeIDFromMachine("abcd-1234 ") {
		t.Fatalf("node id should ignore case and surrounding spaces: %q vs %q", id, nodeIDFromMachine("abcd-1234 "))
	}
	if id == nodeIDFromMachine("other-machine") {
		t.Fatal("different machines must produce different node ids")
	}
}

func TestEnsureIdentityStable(t *testing.T) {
	root := t.TempDir()

	first, err := ensureIdentity(root, "machine-a")
	if err != nil {
		t.Fatal(err)
	}
	if first.NodeID != nodeIDFromMachine("machine-a") || first.MachineSource != "os" {
		t.Fatalf("identity = %+v", first)
	}

	second, err := ensureIdentity(root, "machine-a")
	if err != nil {
		t.Fatal(err)
	}
	if second.NodeID != first.NodeID || second.MachineID != first.MachineID {
		t.Fatalf("identity changed between loads: %+v vs %+v", first, second)
	}

	raw, err := os.ReadFile(filepath.Join(Dir(root), "identity.json"))
	if err != nil {
		t.Fatalf("identity.json not written: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("identity.json is empty")
	}
}

func TestEnsureIdentityFallback(t *testing.T) {
	root := t.TempDir()

	first, err := ensureIdentity(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if first.MachineSource != "generated" || first.MachineID == "" {
		t.Fatalf("fallback identity = %+v", first)
	}

	second, err := ensureIdentity(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if second.MachineID != first.MachineID || second.NodeID != first.NodeID {
		t.Fatalf("fallback identity not reused: %+v vs %+v", first, second)
	}
}

func TestConfigRoundTrip(t *testing.T) {
	root := t.TempDir()

	cfg, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled {
		t.Fatal("LAN chat must be enabled by default (D-27)")
	}
	if cfg.Visibility != VisibilityNormal {
		t.Fatalf("visibility = %q", cfg.Visibility)
	}
	if cfg.AutoAcceptMB != 0 {
		t.Fatalf("auto accept = %d, want 0", cfg.AutoAcceptMB)
	}
	if cfg.SoundAlert {
		t.Fatal("sound alert must be off by default")
	}
	if cfg.SystemNotify {
		t.Fatal("system notification must be off by default")
	}
	if cfg.SoundName != AlertSoundDidi {
		t.Fatalf("default alert sound = %q, want %q", cfg.SoundName, AlertSoundDidi)
	}
	if len(cfg.Aliases) != 0 {
		t.Fatalf("aliases should be empty by default: %+v", cfg.Aliases)
	}

	// 默认启用，但用户关掉后必须能落盘成关闭（旧配置带 enabled 字段即尊重用户选择）。
	cfg.Enabled = false
	cfg.Visibility = "unknown"
	cfg.TCPPort = 0
	cfg.UDPPort = 70000
	cfg.AutoAcceptMB = -1
	cfg.SoundAlert = true
	cfg.SoundName = AlertSoundKeke
	cfg.SystemNotify = true
	cfg.Aliases = map[string]string{"peer": "阿林"}
	if err := SaveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Enabled {
		t.Fatal("disabled flag was not persisted")
	}
	if loaded.Visibility != VisibilityNormal {
		t.Fatalf("visibility = %q, want normal", loaded.Visibility)
	}
	if loaded.TCPPort != DefaultTCPPort || loaded.UDPPort != DefaultUDPPort {
		t.Fatalf("ports = %d/%d", loaded.TCPPort, loaded.UDPPort)
	}
	if loaded.AutoAcceptMB != 0 {
		t.Fatalf("auto accept = %d, want 0", loaded.AutoAcceptMB)
	}
	if !loaded.SoundAlert {
		t.Fatal("sound alert flag was not persisted")
	}
	if loaded.SoundName != AlertSoundKeke {
		t.Fatalf("alert sound = %q, want %q", loaded.SoundName, AlertSoundKeke)
	}
	if !loaded.SystemNotify {
		t.Fatal("system notification flag was not persisted")
	}
	if loaded.Aliases["peer"] != "阿林" {
		t.Fatalf("aliases = %+v", loaded.Aliases)
	}
}

func TestProfileRoundTrip(t *testing.T) {
	root := t.TempDir()

	if _, err := loadProfile(root); err != nil {
		t.Fatal(err)
	}
	want := Profile{NodeID: "ABCDEFGHIJKLMNOP", Nick: "dev-pc", Visibility: VisibilityInvisible, AvatarVer: 3}
	if err := saveProfile(root, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	if got.NodeID != want.NodeID || got.Nick != want.Nick || got.Visibility != want.Visibility || got.AvatarVer != want.AvatarVer {
		t.Fatalf("profile = %+v, want %+v", got, want)
	}
}
