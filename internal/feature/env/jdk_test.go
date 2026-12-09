package env

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseJavaVersion(t *testing.T) {
	release := "IMPLEMENTOR=\"Eclipse Adoptium\"\nJAVA_VERSION=\"21.0.2\"\nOS_NAME=\"Windows\"\n"
	if got := parseJavaVersion(release); got != "21.0.2" {
		t.Fatalf("parseJavaVersion = %q", got)
	}
	if got := parseJavaVersion("no version here"); got != "" {
		t.Fatalf("parseJavaVersion without key = %q", got)
	}
}

// makeJDK 造一个最小的 JDK 目录，供扫描测试使用。
//
// 返回值是**解析后的真实路径**：inspectJDK 会对候选目录做 filepath.EvalSymlinks，
// 而 Windows 的 EvalSymlinks 会把 8.3 短名换成长期名（GitHub runner 的 %TEMP% 恰好是
// `C:\Users\RUNNER~1\AppData\Local\Temp`）。直接返回 t.TempDir() 的短路径，
// 「扫描结果的 Home == 期望 Home」在 CI 上恒为假——本机用户名短，看不出来。
func makeJDK(t *testing.T, parent, name, version string) string {
	t.Helper()
	home := filepath.Join(parent, name)
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	java := "java"
	if runtime.GOOS == "windows" {
		java = "java.exe"
	}
	if err := os.WriteFile(filepath.Join(bin, java), []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	release := "JAVA_VERSION=\"" + version + "\"\n"
	if err := os.WriteFile(filepath.Join(home, "release"), []byte(release), 0o644); err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		return resolved
	}
	return home
}

func TestInspectJDK(t *testing.T) {
	root := t.TempDir()
	home := makeJDK(t, root, "jdk-21", "21.0.2")

	jdk, ok := inspectJDK(home, runtime.GOOS)
	if !ok {
		t.Fatal("inspectJDK rejected a valid JDK")
	}
	if jdk.Version != "21.0.2" {
		t.Fatalf("Version = %q", jdk.Version)
	}
	if _, ok := inspectJDK(filepath.Join(root, "not-a-jdk"), runtime.GOOS); ok {
		t.Fatal("inspectJDK accepted a non-JDK")
	}
}

func TestFindJDKsIn(t *testing.T) {
	root := t.TempDir()
	makeJDK(t, root, "jdk-17", "17.0.10")
	makeJDK(t, root, "jdk-21", "21.0.2")
	if err := os.MkdirAll(filepath.Join(root, "random"), 0o755); err != nil {
		t.Fatal(err)
	}

	found := findJDKsIn(root, "manual", runtime.GOOS)
	if len(found) != 2 {
		t.Fatalf("findJDKsIn = %d candidates, want 2: %+v", len(found), found)
	}
}

func TestScanJDKsDedupesCurrent(t *testing.T) {
	root := t.TempDir()
	home := makeJDK(t, root, "jdk-17", "17.0.10")

	found := scanJDKsWithRoots(runtime.GOOS, home, nil, []jdkRoot{{Path: root, Source: "test"}})
	seen := 0
	for _, jdk := range found {
		if normalizePathKey(jdk.Home, runtime.GOOS) == normalizePathKey(home, runtime.GOOS) {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("current JDK appeared %d times, want 1: %+v", seen, found)
	}
}

// TestDetectActiveJDKPrefersPath PATH 中的 java 决定系统实际使用的 JDK。
func TestDetectActiveJDKPrefersPath(t *testing.T) {
	root := t.TempDir()
	fromPath := makeJDK(t, root, "jdk-21", "21.0.2")
	fromHome := makeJDK(t, root, "jdk-17", "17.0.10")

	t.Setenv("PATH", filepath.Join(fromPath, "bin"))
	home, source := detectActiveJDK(fromHome)
	if source != "path" {
		t.Fatalf("source = %q, want path", source)
	}
	if normalizePathKey(home, runtime.GOOS) != normalizePathKey(fromPath, runtime.GOOS) {
		t.Fatalf("home = %q, want %q", home, fromPath)
	}
}

// TestDetectActiveJDKFallsBackToJavaHome PATH 里找不到 java 时回落到 JAVA_HOME。
func TestDetectActiveJDKFallsBackToJavaHome(t *testing.T) {
	root := t.TempDir()
	empty := filepath.Join(root, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	fromHome := makeJDK(t, root, "jdk-17", "17.0.10")

	t.Setenv("PATH", empty)
	home, source := detectActiveJDK(fromHome)
	if source != "javaHome" {
		t.Fatalf("source = %q, want javaHome", source)
	}
	if normalizePathKey(home, runtime.GOOS) != normalizePathKey(fromHome, runtime.GOOS) {
		t.Fatalf("home = %q, want %q", home, fromHome)
	}
}

// TestJDKRootsIncludeCommonInstallPaths 常见手工安装目录必须进入扫描范围。
func TestJDKRootsIncludeCommonInstallPaths(t *testing.T) {
	hasSuffix := func(roots []jdkRoot, suffix string) bool {
		for _, root := range roots {
			if strings.HasSuffix(filepath.ToSlash(root.Path), suffix) {
				return true
			}
		}
		return false
	}

	windows := jdkRoots("windows", `C:\Users\dev`)
	for _, want := range []string{"/Java", "/Program Files/Java", "/Program Files/Jdk"} {
		if !hasSuffix(windows, want) {
			t.Fatalf("windows roots missing %q: %+v", want, windows)
		}
	}

	linux := jdkRoots("linux", "/home/dev")
	for _, want := range []string{"/usr/lib/jvm", "/usr/java", "/opt/java", "/opt/jdk", "/usr/local/jdk"} {
		if !hasSuffix(linux, want) {
			t.Fatalf("linux roots missing %q: %+v", want, linux)
		}
	}
}

// release 里有版本时不该起子进程：发行版是 GUI 程序，`java -version` 每次都会闪一下
// 控制台窗口，扫描 N 个 JDK 就连闪 N 次。
func TestVersionOutputPrefersReleaseFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "definitely-missing")
	if got := versionOutput(JDK{Home: missing, Version: "17.0.2"}, runtime.GOOS); got != `java version "17.0.2"` {
		t.Fatalf("versionOutput with release = %q", got)
	}
	// release 缺失（Version 为空）才回退执行；可执行文件不存在时返回空，不 panic。
	if got := versionOutput(JDK{Home: missing}, runtime.GOOS); got != "" {
		t.Fatalf("versionOutput fallback = %q, want empty", got)
	}
}
