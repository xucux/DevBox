package proxy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

// sessionFileName 是系统代理接管快照文件名（位于 proxy 数据目录）。
const sessionFileName = "session.json"

// errSysProxyUnsupported 表示当前平台没有可自动读写的系统代理（界面改给手动指引）。
var errSysProxyUnsupported = errors.New("当前平台不支持自动设置系统代理")

// proxySession 是接管系统代理时落的原值快照：进程异常退出后下次进入据此提示并可一键还原。
type proxySession struct {
	Snapshot platform.SystemProxy `json:"snapshot"`
	Addr     string               `json:"addr"`
	PID      int                  `json:"pid"`
	Created  time.Time            `json:"created"`
}

// sessionPath 是快照文件路径。
func (f *Feature) sessionPath() string { return filepath.Join(f.deps.DataDir, sessionFileName) }

// readSession 读取残留快照；文件不存在或内容损坏时返回 nil。
func (f *Feature) readSession() *proxySession {
	raw, err := os.ReadFile(f.sessionPath())
	if err != nil {
		return nil
	}
	var s proxySession
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil
	}
	return &s
}

func (f *Feature) writeSession(s proxySession) error {
	if err := os.MkdirAll(f.deps.DataDir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.sessionPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.sessionPath())
}

func (f *Feature) removeSession() {
	_ = os.Remove(f.sessionPath())
}

// takeoverSystemProxy 把工具条「系统代理」开关打开：读原值快照 → 写系统代理 → 落快照文件。
//
// 这里没有「开始抓包自动接管」：开关默认关，只有用户点开才走这条路（审阅结论 Q2）。
func (f *Feature) takeoverSystemProxy() error {
	snap, err := f.deps.ReadSysProxy()
	if err != nil {
		return err
	}
	if !snap.Supported {
		return errSysProxyUnsupported
	}
	if err := f.deps.WriteSysProxy(f.addr); err != nil {
		return err
	}
	if err := f.writeSession(proxySession{
		Snapshot: snap, Addr: f.addr, PID: os.Getpid(), Created: time.Now(),
	}); err != nil {
		// 快照落盘失败时立刻回滚，避免「接管了却没有可还原的快照」。
		_ = f.deps.RestoreSysProxy(snap)
		return err
	}
	f.origProxy = snap
	f.takeover = true
	return nil
}

// restoreSystemProxy 把开关关闭：原样写回快照并删除快照文件。
func (f *Feature) restoreSystemProxy() error {
	if err := f.deps.RestoreSysProxy(f.origProxy); err != nil {
		return err
	}
	f.takeover = false
	f.origProxy = platform.SystemProxy{}
	f.removeSession()
	return nil
}

// restoreResidual 处理上次异常退出留下的接管：还原快照并删除文件。
func (f *Feature) restoreResidual() error {
	if f.residual == nil {
		return nil
	}
	if err := f.deps.RestoreSysProxy(f.residual.Snapshot); err != nil {
		return err
	}
	f.removeSession()
	f.residual = nil
	return nil
}
