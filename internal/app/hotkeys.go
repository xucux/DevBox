package app

import (
	"fmt"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/internal/core"
)

// globalHotkey 是一条系统级快捷键的注册位。
//
// 设置页允许用户改键或关掉热键，所以注册不能只在启动时做一次：
// bind 先解绑旧组合再按新配置注册，失败时保持「未绑定」并由调用方提示。
// 回调可能不在窗口线程，调用方负责把动作投递回窗口线程（invalidator.Post）。
type globalHotkey struct {
	stop func()
	spec string
}

// bind 解绑旧组合并按新配置注册；enabled 为 false 或 spec 为空时只解绑。
func (h *globalHotkey) bind(spec string, enabled bool, pressed func()) error {
	h.release()
	if !enabled || spec == "" {
		return nil
	}
	hotkey, ok := core.ParseHotkey(spec)
	if !ok {
		return fmt.Errorf("不支持的快捷键写法：%s", spec)
	}
	stop, err := vivaapp.RegisterGlobalShortcut(vivaapp.GlobalShortcut{
		Modifiers: hotkeyModifiers(hotkey),
		Key:       hotkey.Key,
	}, pressed)
	if err != nil {
		return err
	}
	h.stop, h.spec = stop, hotkey.String()
	return nil
}

// release 解绑当前组合；幂等。
func (h *globalHotkey) release() {
	if h.stop != nil {
		h.stop()
		h.stop = nil
	}
	h.spec = ""
}

// hotkeyModifiers 把 core 的解析结果映射成框架的修饰键位。
func hotkeyModifiers(h core.Hotkey) gfx.Modifiers {
	var mods gfx.Modifiers
	if h.Ctrl {
		mods |= gfx.ModifierControl
	}
	if h.Alt {
		mods |= gfx.ModifierAlt
	}
	if h.Shift {
		mods |= gfx.ModifierShift
	}
	if h.Meta {
		mods |= gfx.ModifierMeta
	}
	return mods
}
