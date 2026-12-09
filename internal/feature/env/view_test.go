package env

import (
	"runtime"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

func testFeature(t *testing.T, store Store, backups *BackupStore) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{I18n: i18n, Store: store, Backups: backups, HomeDir: t.TempDir()})
}

func TestApplySwitchJDKWritesUserEnvAndSnapshots(t *testing.T) {
	store := newFakeStore()
	store.sep = ";"
	store.mustSet(platform.EnvUser, "JAVA_HOME", `C:\oldjdk`, false)
	oldPath := `C:\oldjdk\bin;C:\Tools`
	store.mustSet(platform.EnvUser, "Path", oldPath, true)

	backups := OpenBackups(t.TempDir())
	f := testFeature(t, store, backups)
	f.javaHome = platform.EnvVar{Name: "JAVA_HOME", Value: `C:\oldjdk`}
	f.pathUser = platform.EnvVar{Name: "Path", Value: oldPath, Expandable: true}
	f.vars = map[string]string{"JAVA_HOME": `C:\oldjdk`}
	f.switchJDK = JDK{Home: `C:\newjdk`, Version: "21.0.2"}

	f.applySwitchJDK()
	if f.err != "" {
		t.Fatalf("applySwitchJDK failed: %s", f.err)
	}

	javaHome, _ := store.Read(platform.EnvUser, "JAVA_HOME")
	if javaHome.Value != `C:\newjdk` {
		t.Fatalf("JAVA_HOME = %q", javaHome.Value)
	}
	path, _ := store.Read(platform.EnvUser, "Path")
	bin := javaBinEntry(`C:\newjdk`)
	if !strings.HasPrefix(path.Value, bin+";") {
		t.Fatalf("Path should start with %q, got %q", bin, path.Value)
	}
	if strings.Contains(strings.ToLower(path.Value), `c:\oldjdk\bin`) {
		t.Fatalf("old JDK bin entry was not removed: %q", path.Value)
	}

	list, err := backups.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("snapshots = %d, want 2", len(list))
	}
	var pathSnap *Snapshot
	for i := range list {
		if list[i].Variable == pathVariableName() {
			pathSnap = &list[i]
		}
	}
	if pathSnap == nil {
		t.Fatalf("no Path snapshot in %+v", list)
	}

	// 回滚 Path 快照应恢复旧值。
	if err := ApplySnapshot(*pathSnap, store); err != nil {
		t.Fatal(err)
	}
	restored, _ := store.Read(platform.EnvUser, "Path")
	if restored.Value != oldPath {
		t.Fatalf("restored Path = %q, want %q", restored.Value, oldPath)
	}
}

func TestNextPathWithPnpm(t *testing.T) {
	f := testFeature(t, newFakeStore(), OpenBackups(t.TempDir()))
	f.pathUser = platform.EnvVar{Name: "Path", Missing: true}

	raw, changed, _ := f.nextPathWithPnpm("/pnpm")
	if !changed {
		t.Fatal("expected a changed Path")
	}
	if raw != pnpmPathEntry() {
		t.Fatalf("raw = %q, want %q", raw, pnpmPathEntry())
	}

	f.pathUser = platform.EnvVar{Name: "Path", Value: raw}
	if _, changed, _ = f.nextPathWithPnpm("/pnpm"); changed {
		t.Fatal("Path already contains PNPM_HOME, should not change")
	}
}

func TestApplyPathSystemWithoutElevationIsRefused(t *testing.T) {
	store := newFakeStore()
	f := testFeature(t, store, OpenBackups(t.TempDir()))
	f.pathScope = platform.EnvSystem
	f.elevated = false
	f.pathEntries = []string{`C:\Added`}
	f.pathOriginal = nil
	f.pathSaveOpen = true

	f.applyPath()
	if f.err == "" {
		t.Fatal("expected an error for system Path without elevation")
	}
	if len(store.writes) != 0 {
		t.Fatalf("store was written despite read-only: %v", store.writes)
	}
}

func TestScanIncludesManualJDK(t *testing.T) {
	root := t.TempDir()
	home := makeJDK(t, root, "manual-jdk", "11.0.22")
	found := scanJDKsWithRoots(runtime.GOOS, "", []string{home}, nil)
	for _, jdk := range found {
		if normalizePathKey(jdk.Home, runtime.GOOS) == normalizePathKey(home, runtime.GOOS) && jdk.Source == "manual" {
			return
		}
	}
	t.Fatalf("manual JDK not found: %+v", found)
}

func TestAddJDKPersistsToConfig(t *testing.T) {
	root := t.TempDir()
	home := makeJDK(t, root, "manual-jdk", "11.0.22")
	cfg := core.Default()
	saved := false

	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{
		I18n: i18n, Store: newFakeStore(), Backups: OpenBackups(t.TempDir()),
		HomeDir: t.TempDir(), Cfg: cfg,
		SaveConfig: func() error { saved = true; return nil },
	})
	f.addJDKText = home
	f.addJDK()

	if len(f.jdks) != 1 {
		t.Fatalf("jdks = %+v", f.jdks)
	}
	if !saved {
		t.Fatal("config was not saved")
	}
	if len(cfg.Env.ManualJDKs) != 1 {
		t.Fatalf("ManualJDKs = %+v", cfg.Env.ManualJDKs)
	}
}

func TestAddPathEntryRejectsDuplicate(t *testing.T) {
	f := testFeature(t, newFakeStore(), OpenBackups(t.TempDir()))
	f.pathEntries = []string{`C:\Tools`}
	f.newEntry = `C:\Tools`
	f.addPathEntry()
	if len(f.pathEntries) != 1 {
		t.Fatalf("duplicate was added: %+v", f.pathEntries)
	}
	if f.newEntry == "" {
		t.Fatal("duplicate input should stay for the user to fix")
	}
}
