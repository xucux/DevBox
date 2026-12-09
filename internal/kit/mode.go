package kit

// Mode 是明暗模式，落盘到 config.json 的 ui.mode。
//
// "system" 表示跟随操作系统外观：由外部把系统当前明暗通过 SetSystemDark 告诉界面，
// kit 只负责在「固定」与「跟随」之间换算，不直接读平台状态（便于测试）。
type Mode string

const (
	ModeLight  Mode = "light"
	ModeDark   Mode = "dark"
	ModeSystem Mode = "system"
)

// Modes 是切换顺序：浅色 → 深色 → 跟随系统 → 浅色。
func Modes() []Mode { return []Mode{ModeLight, ModeDark, ModeSystem} }

// NormalizeMode 归一化配置里的模式；未知值按深色处理（与历史默认一致）。
func NormalizeMode(raw string) Mode {
	switch Mode(raw) {
	case ModeLight:
		return ModeLight
	case ModeSystem:
		return ModeSystem
	default:
		return ModeDark
	}
}

// Next 返回切换顺序里的下一个模式，供按钮循环使用。
func (m Mode) Next() Mode {
	modes := Modes()
	for idx, mode := range modes {
		if mode == NormalizeMode(string(m)) {
			return modes[(idx+1)%len(modes)]
		}
	}
	return modes[0]
}

// NameKey 返回模式的 i18n 键。
func (m Mode) NameKey() string { return "shell.mode." + string(NormalizeMode(string(m))) }

// ResolveDark 把模式与系统外观换算成「当前是不是深色」。
func (m Mode) ResolveDark(systemDark bool) bool {
	switch NormalizeMode(string(m)) {
	case ModeLight:
		return false
	case ModeSystem:
		return systemDark
	default:
		return true
	}
}
