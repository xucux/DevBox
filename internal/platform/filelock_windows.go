//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 文件占用查询的 Windows 实现：Restart Manager（rstrtmgr.dll）。
//
// Restart Manager 是 Windows 官方「谁锁着这个文件」的接口（资源管理器删除被占用文件
// 时弹的那张表就是它），比逐个进程猜句柄可靠。x/sys/windows 没有导出，自己取 proc。
//
// DLL 句柄懒加载：包级 NewLazySystemDLL 会让 go test 的 PIE 测试二进制在 init
// 阶段以 -1 退出（fixdoc/2026-12-06-平台包测试二进制异常退出.md）。

// rmProcs 是 Restart Manager 的四个函数。
type rmProcs struct {
	startSession *windows.LazyProc
	register     *windows.LazyProc
	getList      *windows.LazyProc
	endSession   *windows.LazyProc
}

var (
	rmOnce sync.Once
	rmAPI  rmProcs
)

// restartManager 懒加载 Restart Manager 函数。
func restartManager() rmProcs {
	rmOnce.Do(func() {
		dll := windows.NewLazySystemDLL("rstrtmgr.dll")
		rmAPI = rmProcs{
			startSession: dll.NewProc("RmStartSession"),
			register:     dll.NewProc("RmRegisterResources"),
			getList:      dll.NewProc("RmGetList"),
			endSession:   dll.NewProc("RmEndSession"),
		}
	})
	return rmAPI
}

// rmSessionKey 是 RmStartSession 要的 GUID 缓冲区（CCH_RM_SESSION_KEY 个 UTF-16 字符）。
const (
	cchRmSessionKey = 32
	rmNoError       = 0
	errorMoreData   = 234
)

// rmUniqueProcess 对应 RM_UNIQUE_PROCESS。
type rmUniqueProcess struct {
	ProcessID        uint32
	ProcessStartTime windows.Filetime
}

// rmProcessInfo 对应 RM_PROCESS_INFO。
type rmProcessInfo struct {
	Process          rmUniqueProcess
	AppName          [256]uint16 // CCH_RM_MAX_APP_NAME + 1
	ServiceShortName [64]uint16  // CCH_RM_MAX_SVC_NAME + 1
	ApplicationType  int32
	AppStatus        uint32
	TSSessionID      uint32
	Restartable      uint32 // BOOL
}

// fileLocks 列出占用 path 的进程。
//
// path 可以是文件或目录。**Restart Manager 不接受直接注册目录**
// （RmGetList 返回 ERROR_ACCESS_DENIED 5），所以目录改成注册它的直接子项
// （最多 maxDirEntries 项）。这样「删不掉这个文件夹，是谁占着」这个主场景可用，
// 但不会递归到很深的层级——递归注册上千个路径会让查询卡住好几秒。
func fileLocks(path string) ([]FileUser, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, wrapErr(ErrNotFound, "解析路径 %s 失败: %v", path, err)
	}
	info, statErr := os.Stat(abs)
	if statErr != nil {
		return nil, wrapErr(ErrNotFound, "路径不存在: %s", abs)
	}

	targets := []string{abs}
	if info.IsDir() {
		targets = dirTargets(abs)
		if len(targets) == 0 {
			// 空目录：没有可注册的资源，也就是没被占用。
			return nil, nil
		}
	}

	var key [cchRmSessionKey]uint16
	var handle uint32
	api := restartManager()
	if rc, _, _ := api.startSession.Call(uintptr(unsafe.Pointer(&handle)), 0, uintptr(unsafe.Pointer(&key[0]))); rc != rmNoError {
		return nil, wrapErr(ErrPermission, "启动 Restart Manager 会话失败（错误码 %d）", rc)
	}
	defer api.endSession.Call(uintptr(handle))

	pointers := make([]*uint16, 0, len(targets))
	for _, target := range targets {
		ptr, err := windows.UTF16PtrFromString(target)
		if err != nil {
			continue
		}
		pointers = append(pointers, ptr)
	}
	if len(pointers) == 0 {
		return nil, nil
	}

	// RmRegisterResources 有 7 个参数，少传会读到未定义的寄存器值。
	// 应用/服务参数都传 0。
	if rc, _, _ := api.register.Call(
		uintptr(handle), uintptr(len(pointers)), uintptr(unsafe.Pointer(&pointers[0])),
		0, 0, // nApplications, rgApplications
		0, 0, // nServices, rgsServiceNames
	); rc != rmNoError {
		return nil, wrapErr(ErrPermission, "注册路径失败（错误码 %d）", rc)
	}

	// RmGetList 是「先问需要多大、再按需重试」的典型两段式调用。
	var needed, count uint32
	var reason uint32
	rc, _, _ := api.getList.Call(
		uintptr(handle), uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&count)),
		0, uintptr(unsafe.Pointer(&reason)),
	)
	if rc == rmNoError && count == 0 {
		return nil, nil
	}
	if rc != errorMoreData && rc != rmNoError {
		return nil, wrapErr(ErrPermission, "查询占用失败（错误码 %d）", rc)
	}
	if needed == 0 {
		return nil, nil
	}

	infos := make([]rmProcessInfo, needed)
	count = needed
	rc, _, _ = api.getList.Call(
		uintptr(handle), uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&count)),
		uintptr(unsafe.Pointer(&infos[0])), uintptr(unsafe.Pointer(&reason)),
	)
	if rc != rmNoError {
		return nil, wrapErr(ErrPermission, "读取占用列表失败（错误码 %d）", rc)
	}

	out := make([]FileUser, 0, count)
	seen := make(map[uint32]bool, count)
	for i := uint32(0); i < count && i < uint32(len(infos)); i++ {
		pid := infos[i].Process.ProcessID
		if seen[pid] {
			continue // 同一进程占了多个子项，只列一次
		}
		seen[pid] = true

		name := windows.UTF16ToString(infos[i].AppName[:])
		user := FileUser{PID: pid, Name: name}
		user.Path = processPath(pid)
		if user.Name == "" && user.Path != "" {
			if idx := strings.LastIndexAny(user.Path, `\/`); idx >= 0 {
				user.Name = user.Path[idx+1:]
			}
		}
		out = append(out, user)
	}
	return out, nil
}

// maxDirEntries 是目录查询最多注册的子项数。
//
// 上限来自实测：注册 200 项大约 30~80ms，再多会让界面明显卡顿，
// 而绝大多数「文件夹删不掉」的现场都是被目录里某个文件挡住的。
const maxDirEntries = 200

// dirTargets 返回目录的直接子项（目录 + 文件），按名字排序保证结果稳定。
func dirTargets(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, filepath.Join(dir, entry.Name()))
		if len(out) == maxDirEntries {
			break
		}
	}
	return out
}

// processPath 按 PID 取完整路径，取不到返回空串。
func processPath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}
