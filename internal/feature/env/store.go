// Package env 是「环境变量」页：JDK 切换、Node/.npmrc、用户与系统 Path 编辑、
// 写前快照与回滚。
//
// 所有写操作都遵循同一条链路：改内存副本 → 展示 old→new diff → 写快照 → 写系统。
// 写入只碰用户级环境变量，系统级只读（见 D-18）。
package env

import (
	"os"
	"strings"

	"github.com/xucux/devbox/internal/platform"
)

// Store 是页面依赖的环境变量存储。
//
// 平台实现见 PlatformStore；单测用内存实现，避免碰真实注册表和用户配置。
type Store interface {
	Read(scope platform.EnvScope, name string) (platform.EnvVar, error)
	Write(scope platform.EnvScope, name, value string, expandable bool) error
	Delete(scope platform.EnvScope, name string) error
	Elevated() bool
	Separator() string
	Expand(value string, vars map[string]string) string
}

// PlatformStore 把 platform 包函数适配成 Store。
type PlatformStore struct{}

// Read 读取持久化环境变量。
func (PlatformStore) Read(scope platform.EnvScope, name string) (platform.EnvVar, error) {
	return platform.ReadEnv(scope, name)
}

// Write 写入持久化环境变量。
func (PlatformStore) Write(scope platform.EnvScope, name, value string, expandable bool) error {
	return platform.WriteEnv(scope, name, value, expandable)
}

// Delete 删除持久化环境变量。
func (PlatformStore) Delete(scope platform.EnvScope, name string) error {
	return platform.DeleteEnv(scope, name)
}

// Elevated 报告当前是否管理员/root。
func (PlatformStore) Elevated() bool { return platform.IsElevated() }

// Separator 返回 Path 条目分隔符。
func (PlatformStore) Separator() string { return platform.PathListSeparator() }

// Expand 用 vars 展开变量引用。
func (PlatformStore) Expand(value string, vars map[string]string) string {
	return platform.ExpandVariables(value, vars)
}

// collectVars 合成变量展开用的查找表：当前进程环境打底，再用注册表里的
// JAVA_HOME / PNPM_HOME 覆盖。
//
// 用注册值而不是进程值，是因为 DevBox 启动后用户可能在别处改了这些变量；
// 只有注册值才能和页面即将写入的值保持一致。
func collectVars(store Store) map[string]string {
	vars := make(map[string]string, 64)
	for _, kv := range os.Environ() {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			vars[kv[:idx]] = kv[idx+1:]
		}
	}
	for _, name := range []string{"JAVA_HOME", "PNPM_HOME"} {
		for _, scope := range []platform.EnvScope{platform.EnvSystem, platform.EnvUser} {
			v, err := store.Read(scope, name)
			if err == nil && !v.Missing && v.Value != "" {
				vars[name] = v.Value
			}
		}
	}
	return vars
}
