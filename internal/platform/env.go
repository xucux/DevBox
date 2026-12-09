package platform

// 环境变量的跨平台声明。
//
// 约定（AGENTS §3）：本文件不写任何 syscall，平台实现在 env_windows.go /
// env_linux.go 里，缺一个平台就编译不过。
//
// 语义：
//   - 变量不存在不是错误，Value 为空字符串、Missing 为 true；
//   - 写入系统级变量需要管理员权限，权限不足返回包装 ErrPermission；
//   - WriteEnv 只写持久化的用户/系统环境，不修改当前进程的 os.Environ()。

// EnvScope 是环境变量的作用域。
type EnvScope int

const (
	// EnvUser 是当前用户的环境变量（Windows 注册表 HKCU\Environment）。
	EnvUser EnvScope = iota
	// EnvSystem 是整机环境变量（Windows HKLM），写入需要管理员权限。
	EnvSystem
)

// String 返回稳定标识，用于日志与快照。
func (s EnvScope) String() string {
	if s == EnvSystem {
		return "system"
	}
	return "user"
}

// EnvVar 是一条持久化环境变量。
type EnvVar struct {
	Name  string
	Value string
	// Expandable 表示原值按变量展开存储（Windows REG_EXPAND_SZ）。
	//
	// 写回时必须保持原类型：用户 Path 里的 %JAVA_HOME% 被当成普通字符串
	// 保存就再也不会展开。
	Expandable bool
	// Missing 表示该变量当前不存在（不是读取失败）。
	Missing bool
}

// ReadEnv 读取指定作用域的变量；不存在时返回 Missing=true 的零值变量。
func ReadEnv(scope EnvScope, name string) (EnvVar, error) { return readEnv(scope, name) }

// WriteEnv 写入变量，expandable 决定 Windows 侧是否用 REG_EXPAND_SZ。
func WriteEnv(scope EnvScope, name, value string, expandable bool) error {
	return writeEnv(scope, name, value, expandable)
}

// DeleteEnv 删除变量；变量本来就不存在时返回 nil。
func DeleteEnv(scope EnvScope, name string) error { return deleteEnv(scope, name) }

// IsElevated 报告当前进程是否拥有管理员/root 权限。
func IsElevated() bool { return isElevated() }

// PathListSeparator 返回 Path/PATH 的条目分隔符：Windows ";"，Linux ":"。
func PathListSeparator() string { return pathListSeparator() }

// ExpandVariables 用 vars 展开字符串里的变量引用。
//
// Windows 展开 %NAME%（不区分大小写）；Linux 展开 $NAME 与 ${NAME}。
// 未知变量保留原样（Windows）或展开为空（Linux 的 shell 语义）。
func ExpandVariables(s string, vars map[string]string) string { return expandVariables(s, vars) }
