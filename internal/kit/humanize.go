package kit

import (
	"errors"

	"github.com/xucux/devbox/internal/platform"
)

// Humanize 把内部错误翻成给人看的一句话。
//
// AGENTS §9：对用户展示走 kit.Humanize，原始错误进日志。这里只做「类别 → 文案」的映射，
// 不带具体参数；需要带路径/PID 的场合由调用方用 Tf 自己拼。
//
// 未识别的错误保留原文：比笼统的「操作失败」更容易被用户搜到解决办法。
func Humanize(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, platform.ErrPermission):
		return "权限不足，请以管理员身份运行"
	case errors.Is(err, platform.ErrNotFound):
		return "目标已不存在"
	case errors.Is(err, platform.ErrExists):
		return "目标已存在"
	case errors.Is(err, platform.ErrUnsupported):
		return "当前平台不支持该操作"
	}
	return err.Error()
}
