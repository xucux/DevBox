package platform

import (
	"errors"
	"fmt"
	"time"
)

// 进程/端口/路由三块的跨平台声明与共享错误。
//
// 约定（AGENTS §3）：本文件不写任何 syscall，平台实现在 process_windows.go /
// process_linux.go 等文件里，缺一个平台就编译不过。

// ErrPermission 表示当前权限不足以完成操作（结束受保护进程、读系统端口表等）。
//
// 界面据此提示「需要管理员权限」，而不是把原始 Win32 错误码直接丢给用户。
var ErrPermission = errors.New("权限不足")

// ErrNotFound 表示目标进程/条目已不存在（枚举与操作之间进程退出了）。
var ErrNotFound = errors.New("目标不存在")

// ErrUnsupported 表示当前平台做不到该能力。
var ErrUnsupported = errors.New("当前平台不支持")

// ErrExists 表示要新增的目标已经存在（如相同路由）。
var ErrExists = errors.New("已存在")

// Process 是一次快照里的一个进程。
type Process struct {
	PID       uint32
	ParentPID uint32
	// Name 是可执行文件名（chrome.exe / bash）；取不到时为空。
	Name string
	// Path 是完整路径；受保护进程可能为空（不是错误）。
	Path string
	// Memory 是工作集/常驻内存字节数（Windows WorkingSetSize、Linux VmRSS）。
	Memory uint64
	// CPUTime 是累计 CPU 时间（内核 + 用户）。
	//
	// 不给「占用率」：一次无状态枚举算不出百分比，交给调用方用两次快照的差值换算。
	CPUTime time.Duration
	// StartedAt 是进程创建时间；取不到时为零值。
	StartedAt time.Time
}

// ListProcesses 枚举当前全部进程。受保护进程的字段可能为空，但不影响其它行。
func ListProcesses() ([]Process, error) { return listProcesses() }

// KillProcess 结束进程。
//
// force=false 先温和请求退出（Windows 发 WM_CLOSE、Linux 发 SIGTERM），超时后再强制；
// force=true 直接终止。权限不足返回包装 ErrPermission 的错误。
func KillProcess(pid uint32, force bool) error { return killProcess(pid, force) }

// FileUser 是持有某个路径的进程。
type FileUser struct {
	PID  uint32
	Name string
	Path string
}

// FileLocks 列出占用 path 的进程；未被占用返回空切片（不是错误）。
//
// path 可以是文件或目录。权限不足、路径不存在分别返回包装后的错误，
// 调用方需要区分「没查到」与「查不了」。
func FileLocks(path string) ([]FileUser, error) { return fileLocks(path) }

// PortEntry 是一条端口占用。
type PortEntry struct {
	// Proto 取值 tcp / tcp6 / udp / udp6。
	Proto string
	// Local 是本地地址，形如 0.0.0.0:8080、[::]:443。
	Local string
	// Remote 是远端地址；UDP 与监听态为空。
	Remote string
	// State 是 TCP 状态（LISTEN / ESTABLISHED / TIME_WAIT…）；UDP 为 "-"。
	State string
	// PID 是属主进程；0 表示系统保留端口取不到属主。
	PID uint32
	// inode 是 Linux 侧反查属主用的 socket inode，其它平台恒为 0。
	inode uint64
}

// ListPorts 枚举全部 TCP/UDP（含 v6）端口占用。
func ListPorts() ([]PortEntry, error) { return listPorts() }

// RouteEntry 是一条 IPv4 路由。
type RouteEntry struct {
	Destination    string // 0.0.0.0
	PrefixLen      int    // 0..32
	Gateway        string // 直连路由为 0.0.0.0
	Interface      string // 网卡友好名；取不到时是索引字符串
	InterfaceIndex int    // 网卡索引；删除时用来唯一定位条目，取不到为 0
	Metric         int
	Proto          string // dhcp | manual | 其它
}

// RouteSpec 是新增一条 IPv4 路由的参数。
type RouteSpec struct {
	Destination    string // 目的网络（主机位必须为 0），如 10.20.0.0
	PrefixLen      int    // 0..32
	Gateway        string // 0.0.0.0 表示直连
	InterfaceIndex int    // 出口网卡索引，来自 ListRouteInterfaces
	Metric         int    // 跃点
}

// RouteInterface 是可用作路由出口的网卡。
type RouteInterface struct {
	Index int
	Name  string
}

// ListRoutes 枚举 IPv4 路由表。
func ListRoutes() ([]RouteEntry, error) { return listRoutes() }

// ListRouteInterfaces 列出可用作路由出口的网卡。
func ListRouteInterfaces() ([]RouteInterface, error) { return listRouteInterfaces() }

// AddRoute 新增一条 IPv4 路由（立即生效，不写入持久路由）。
//
// 需要管理员/root 权限：不足返回包装 ErrPermission 的错误；
// 相同路由已存在返回包装 ErrExists 的错误。
func AddRoute(spec RouteSpec) error { return addRoute(spec) }

// DeleteRoute 删除一条 IPv4 路由（按目的/前缀/网关/接口/跃点匹配当前生效条目）。
//
// 需要管理员/root 权限：不足返回包装 ErrPermission 的错误；
// 条目已不存在返回包装 ErrNotFound 的错误。
func DeleteRoute(entry RouteEntry) error { return deleteRoute(entry) }

// wrapErr 给平台错误加上人话前缀，同时保留 errors.Is 判断链。
//
// 平台实现里用它统一收口，避免各处手写 fmt.Errorf 忘记 %w 导致
// errors.Is(err, ErrPermission) 失效。
func wrapErr(kind error, format string, args ...any) error {
	return fmt.Errorf("%w: %s", kind, fmt.Sprintf(format, args...))
}
