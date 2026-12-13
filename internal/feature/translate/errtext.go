package translate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/xucux/devbox/internal/kit"
)

// text 返回当前语言的文案；词典缺失（或 i18n 为 nil，测试里）时用中文兜底。
//
// 用「查不到返回键本身」判断而不是直接比较，是因为 kit.I18n.T 的契约就是如此
// （见 internal/kit/i18n.go），这样漏翻的键在界面上会显示成键名，便于发现。
func text(i18n *kit.I18n, key, fallback string) string {
	if i18n == nil {
		return fallback
	}
	if s := i18n.T(key); s != "" && s != key {
		return s
	}
	return fallback
}

// engineError 组装一个结构化错误。
func engineError(id EngineID, status int, code string, detail []byte, key, fallback string) *EngineError {
	return &EngineError{
		Engine:   id,
		Code:     code,
		Status:   status,
		Detail:   truncateDetail(detail),
		Key:      key,
		Fallback: fallback,
	}
}

// emptyTextError 是「点了翻译但没输入」。
func emptyTextError() *EngineError {
	return &EngineError{
		Key:      "translate.err.empty",
		Fallback: "请先输入要翻译的内容",
	}
}

// unsupportedLangError 是「当前引擎不支持这个语种」。
//
// 正常流程里界面会把不支持的语种灰显，走到这里说明配置被手改过或回落逻辑有漏。
func unsupportedLangError(id EngineID, c LangCode) *EngineError {
	return &EngineError{
		Engine:   id,
		Code:     "UnsupportedLanguage",
		Key:      "translate.err.lang",
		Fallback: fmt.Sprintf("%s 不支持该语种（%s）", engineName(id), c),
	}
}

// notConfiguredError 是「没配凭证就发起请求」。
func notConfiguredError(id EngineID) *EngineError {
	return &EngineError{
		Engine:   id,
		Code:     "NotConfigured",
		Key:      "translate.err.notConfigured",
		Fallback: fmt.Sprintf("还没有配置%s的凭证", engineName(id)),
	}
}

// engineName 是错误文案里的引擎名（不带 i18n：错误兜底统一用中文）。
func engineName(id EngineID) string {
	switch id {
	case EngineTencent:
		return "腾讯云翻译"
	case EngineDeepL:
		return "DeepL 翻译"
	default:
		return "阿里云翻译"
	}
}

// aliyunError 把阿里云的失败响应映射成人话。
//
// 阿里云的 Code 既可能是数字（200）也可能是字符串（InvalidAccessKeyId.NotFound），
// 错误码一律按「去空格转小写后包含匹配」处理，避免大小写与后缀差异漏判。
func aliyunError(status int, code, message string, detail []byte) *EngineError {
	lower := strings.ToLower(strings.TrimSpace(code))
	fallback := strings.TrimSpace(message)
	if fallback == "" {
		fallback = fmt.Sprintf("阿里云返回错误（%s）", code)
	}
	switch {
	case strings.Contains(lower, "invalidaccesskeyid"):
		return engineError(EngineAliyun, status, code, detail,
			"translate.err.aliyun.invalidKey", "AccessKeyId 不存在，请核对或重新生成")
	case strings.Contains(lower, "signaturedoesnotmatch"):
		return engineError(EngineAliyun, status, code, detail,
			"translate.err.aliyun.signature", "AccessKeySecret 不匹配（注意首尾空格）")
	case strings.Contains(lower, "forbidden"), strings.Contains(lower, "nopermission"),
		strings.Contains(lower, "unauthorized"):
		return engineError(EngineAliyun, status, code, detail,
			"translate.err.aliyun.forbidden", "该账号未开通机器翻译服务")
	}
	return engineError(EngineAliyun, status, code, detail, "translate.err.aliyun.unknown", fallback)
}

// tencentError 把腾讯云 TMT 的错误码映射成人话。
//
// 错误码是稳定的枚举，按精确匹配；未知码保留厂商原文，再附一句「请到控制台核对」。
func tencentError(status int, code, message string, detail []byte) *EngineError {
	fallback := strings.TrimSpace(message)
	if fallback == "" {
		fallback = fmt.Sprintf("腾讯云返回错误（%s）", code)
	}
	switch code {
	case "AuthFailure.SignatureFailure", "AuthFailure.SecretIdNotFound",
		"AuthFailure.SignatureExpire", "AuthFailure.UnauthorizedOperation":
		return engineError(EngineTencent, status, code, detail,
			"translate.err.tencent.auth", "密钥不匹配或地域填错，请核对 SecretId / SecretKey 与地域")
	case "FailedOperation.UserNotRegistered":
		return engineError(EngineTencent, status, code, detail,
			"translate.err.tencent.unregistered", "未开通腾讯云机器翻译，请先在控制台开通")
	case "FailedOperation.NoFreeAmount":
		return engineError(EngineTencent, status, code, detail,
			"translate.err.tencent.noFreeAmount", "本月免费额度已用完")
	case "FailedOperation.ServiceIsolate":
		return engineError(EngineTencent, status, code, detail,
			"translate.err.tencent.isolated", "账号欠费停机，请充值后重试")
	case "UnsupportedOperation.TextTooLong", "FailedOperation.TextTooLong":
		return engineError(EngineTencent, status, code, detail,
			"translate.err.tencent.tooLong", "单次文本超长；已按段落分片，仍报错说明单片过大")
	case "LimitExceeded.LimitExceeded", "RequestLimitExceeded":
		return engineError(EngineTencent, status, code, detail,
			"translate.err.rate", "请求过于频繁，请稍后重试")
	}
	return engineError(EngineTencent, status, code, detail, "translate.err.tencent.unknown", fallback)
}

// deeplError 把 DeepL 的 HTTP 状态映射成人话。
//
// DeepL 的错误体是 {"message": "..."}，message 直接可读但常是英文，兜底仍用中文。
func deeplError(status int, detail []byte) *EngineError {
	switch status {
	case http.StatusForbidden: // 403
		return engineError(EngineDeepL, status, "403", detail,
			"translate.err.deepl.key", "DeepL 认证密钥无效")
	case 456: // Quota exceeded（DeepL 自定义状态码）
		return engineError(EngineDeepL, status, "456", detail,
			"translate.err.deepl.quota", "DeepL 本月额度已用完")
	case http.StatusTooManyRequests: // 429
		return engineError(EngineDeepL, status, "429", detail,
			"translate.err.rate", "请求过于频繁，请稍后重试")
	case http.StatusBadRequest: // 400
		return engineError(EngineDeepL, status, "400", detail,
			"translate.err.deepl.request", "请求参数被 DeepL 拒绝（多为语种码或空文本）")
	}
	return engineError(EngineDeepL, status, fmt.Sprintf("HTTP %d", status), detail,
		"translate.err.http", fmt.Sprintf("DeepL 返回 HTTP %d", status))
}

// httpError 是「响应不是预期的 JSON」：网关 502、代理返回 HTML 登录页等。
func httpError(id EngineID, status int, detail []byte) *EngineError {
	return engineError(id, status, fmt.Sprintf("HTTP %d", status), detail,
		"translate.err.badResponse",
		fmt.Sprintf("%s 返回了无法解析的响应（HTTP %d）", engineName(id), status))
}

// badResponseError 是「JSON 能读，但缺了关键字段」。
func badResponseError(id EngineID, status int, detail []byte) *EngineError {
	return engineError(id, status, "BadResponse", detail,
		"translate.err.badResponse",
		fmt.Sprintf("%s 的响应缺少译文字段", engineName(id)))
}

// networkError 是「请求没发出去/没读完」：连接失败、超时、代理拒绝。
//
// 超时与取消单独成键：用户看到「请求超时」才知道是网络，而不是密钥错。
func networkError(id EngineID, err error) *EngineError {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &EngineError{
			Engine:   id,
			Key:      "translate.err.timeout",
			Fallback: "请求超时，请检查网络或代理",
			Detail:   err.Error(),
		}
	case errors.Is(err, context.Canceled):
		return &EngineError{
			Engine:   id,
			Key:      "translate.err.canceled",
			Fallback: "已取消",
			Detail:   err.Error(),
		}
	}
	return &EngineError{
		Engine:   id,
		Key:      "translate.err.network",
		Fallback: fmt.Sprintf("连接%s失败：%v", engineName(id), err),
		Detail:   err.Error(),
	}
}
