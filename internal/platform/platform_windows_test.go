//go:build windows

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 这些用例在真机上跑：进程/端口/路由都是「本机一定有的东西」，
// 断言只验证「非空 + 字段形状合理」，不依赖具体机器状态。

func TestListProcessesReturnsSelf(t *testing.T) {
	procs, err := ListProcesses()
	if err != nil {
		t.Fatalf("枚举进程失败: %v", err)
	}
	if len(procs) < 4 {
		t.Fatalf("进程数异常少: %d", len(procs))
	}

	var found bool
	for _, p := range procs {
		// PID 0 是 Windows 的 System Idle Process，ToolHelp32 会枚举到，属正常。
		if p.Name == "" && p.Path == "" {
			t.Fatalf("进程 %d 既没有名字也没有路径", p.PID)
		}
		if p.PID == uint32(os.Getpid()) {
			found = true
		}
	}
	if !found {
		t.Fatal("进程表里找不到当前测试进程自身")
	}
}

func TestListPortsHasShape(t *testing.T) {
	ports, err := ListPorts()
	if err != nil {
		t.Fatalf("枚举端口失败: %v", err)
	}
	if len(ports) == 0 {
		t.Fatal("端口表为空（本机至少应有监听端口）")
	}
	for _, p := range ports {
		if !strings.HasPrefix(p.Proto, "tcp") && !strings.HasPrefix(p.Proto, "udp") {
			t.Fatalf("协议名异常: %q", p.Proto)
		}
		if p.Local == "" || !strings.Contains(p.Local, ":") {
			t.Fatalf("本地地址异常: %q", p.Local)
		}
		if strings.HasPrefix(p.Proto, "tcp") && p.State == "" {
			t.Fatal("TCP 条目缺少状态")
		}
	}
}

func TestListRoutesHasDefault(t *testing.T) {
	routes, err := ListRoutes()
	if err != nil {
		t.Fatalf("枚举路由失败: %v", err)
	}
	if len(routes) == 0 {
		t.Fatal("路由表为空")
	}
	var hasDefault bool
	for _, r := range routes {
		if r.PrefixLen < 0 || r.PrefixLen > 32 {
			t.Fatalf("前缀长度越界: %d", r.PrefixLen)
		}
		if r.Destination == "0.0.0.0" && r.PrefixLen == 0 {
			hasDefault = true
			if r.Gateway == "0.0.0.0" {
				t.Fatal("默认路由没有网关")
			}
		}
	}
	if !hasDefault {
		t.Fatal("找不到默认路由")
	}
}

// TestFileLocksOnMissingPath 验证「路径不存在」与「没被占用」是两种结果。
func TestFileLocksOnMissingPath(t *testing.T) {
	if _, err := FileLocks(`C:\definitely-not-a-real-path-devbox`); err == nil {
		t.Fatal("不存在的路径应当报错，而不是当成「未占用」")
	}
}

// TestDirTargetsSkipsDirsAndJunctions 验证目录查询只注册普通文件。
//
// 一旦把子目录或重解析点交给 Restart Manager，RmGetList 会对整批返回
// ERROR_ACCESS_DENIED(5)，界面就会误报「权限不足」——fixdoc/2026-12-30-目录占用查询误报权限不足.md。
func TestDirTargetsSkipsDirsAndJunctions(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(dir, "link")
	// junction（mklink /J）不需要管理员权限；建不出来就不验证这一项。
	if err := exec.Command("cmd", "/c", "mklink", "/J", junction, filepath.Join(dir, "sub")).Run(); err == nil {
		t.Cleanup(func() { _ = os.Remove(junction) })
	}

	got := dirTargets(dir)
	if len(got) != 1 || got[0] != file {
		t.Fatalf("目录应只返回普通文件 %q，实际得到 %v", file, got)
	}

	users, err := FileLocks(dir)
	if err != nil {
		t.Fatalf("查询含子目录的目录不应失败: %v", err)
	}
	if len(users) != 0 {
		t.Fatalf("临时目录不应有占用者，得到 %v", users)
	}
}
