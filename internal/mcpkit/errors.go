package mcpkit

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/xucux/devbox/internal/kit"
)

// HumanizeError 把底层错误翻成给人看的一句话（计划 §5.7）。
//
// 原始错误仍然进日志与「复制详情」，这里只负责让错误条读得懂：
// 401/403 要告诉人去设置里填 Authorization，-32022 要列出服务器支持的版本。
func HumanizeError(i18n *kit.I18n, err error) string {
	if err == nil {
		return ""
	}
	var rpcErr *rpcError
	if errors.As(err, &rpcErr) {
		switch rpcErr.Code {
		case -32022:
			if supported := rpcErr.Supported(); len(supported) > 0 {
				return i18n.Tf("mcp.error.versionUnsupported", "versions", joinStrings(supported))
			}
			return i18n.T("mcp.error.versionUnsupportedNoList")
		case -32601:
			return i18n.T("mcp.error.methodMissing")
		}
		return err.Error()
	}
	var httpErr *httpError
	if errors.As(err, &httpErr) {
		switch httpErr.Status {
		case 401, 403:
			return i18n.T("mcp.error.unauthorized")
		case 404:
			return i18n.Tf("mcp.error.notFound", "status", "404")
		case 405:
			return i18n.T("mcp.error.methodNotAllowed")
		case 406:
			return i18n.T("mcp.error.notAcceptable")
		}
		return RedactText(httpErr.Error())
	}
	switch {
	case errors.Is(err, context.Canceled):
		return i18n.T("mcp.detail.cancelled")
	case errors.Is(err, context.DeadlineExceeded):
		return i18n.T("mcp.error.timeout")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return i18n.T("mcp.error.timeout")
	}
	return RedactText(err.Error())
}

// RedactText 把文本里出现的 URL 查询串凭据打码（日志与错误条都会用到）。
func RedactText(text string) string {
	if !strings.Contains(text, "?") {
		return text
	}
	fields := strings.Fields(text)
	for index, field := range fields {
		if strings.Contains(field, "?") {
			fields[index] = RedactURL(field)
		}
	}
	return strings.Join(fields, " ")
}

// RedactURL 把 URL 查询串里疑似凭据的参数值替换成 ****。
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	query := u.Query()
	changed := false
	for name := range query {
		if IsSecretName(name) {
			query.Set(name, "****")
			changed = true
		}
	}
	if !changed {
		return raw
	}
	u.RawQuery = query.Encode()
	return u.String()
}

// IsSecretName 判断查询参数名 / 头名是否像凭据。
//
// 只按关键词粗判：MCP server 的鉴权头五花八门，宁可多打码也不要把 token 写进日志与工单。
func IsSecretName(name string) bool {
	lower := strings.ToLower(name)
	for _, token := range []string{"token", "secret", "key", "password", "passwd", "auth", "cookie", "sig", "signature"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// IsMethodMissing 报告错误是不是「服务器没有这个方法」（JSON-RPC -32601）。
//
// 界面要区分「连接失败」与「这个 server 就是没有 tools」——后者不是错误，是空列表。
func IsMethodMissing(err error) bool {
	var rpcErr *rpcError
	return errors.As(err, &rpcErr) && rpcErr.Code == -32601
}
