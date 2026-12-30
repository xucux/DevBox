// Package proxy 是抓包代理：本地 HTTP 代理（P1 纯 HTTP 转发 + CONNECT 隧道透传），
// 记录只在内存，界面左侧列表、右侧详情，系统代理由工具条开关手动接管。
//
// 边界：本包只依赖标准库、kit、core、platform；P2 再加入根 CA 与 HTTPS 中间人解密。
package proxy

import "time"

// Header 是一条 HTTP 头（按名字排序展示，多值头拆成多行）。
type Header struct {
	Name  string
	Value string
}

// Cookie 是 Cookie / Set-Cookie 里解析出来的一行。
type Cookie struct {
	Name     string
	Value    string
	Domain   string
	Path     string
	Expires  string
	Secure   bool
	HTTPOnly bool
}

// Message 是请求或响应一侧的抓包结果。
//
// Body 只保留前 BodyLimitKB 字节（Truncated 标出截断），BodySize 始终是实际转发字节数；
// Trimmed 表示内存预算裁剪时正文已被释放，元信息（头、状态、大小）仍在。
type Message struct {
	Headers     []Header
	Cookies     []Cookie
	ContentType string
	Encoding    string
	Body        []byte
	BodySize    int64
	Truncated   bool
	Trimmed     bool
}

// CertInfo 是上游服务器 TLS 证书的摘要（General 里展示，帮助判断对方身份）。
type CertInfo struct {
	Subject  string // 证书 CN（没有 CN 时用主题串）
	Issuer   string // 签发者 CN
	NotAfter time.Time
	Trusted  bool // 能否通过系统根证书校验
}

// Flow 是一次代理请求的抓包记录。ID 由 Store 单调分配，界面用 ID 定位选中项。
type Flow struct {
	ID         uint64
	Start      time.Time
	Duration   time.Duration
	Method     string
	Scheme     string // http / https（CONNECT 记为 https）
	Host       string
	Path       string
	Query      string
	URL        string
	Proto      string
	TLS        bool // 原始请求是 HTTPS
	Decrypted  bool // 已中间人解密（Req/Resp 有完整头与正文）
	Tunnel     bool // CONNECT 透传，不解析内容
	WebSocket  bool // MITM 内见到 WebSocket 升级：只记握手头与收发字节
	Upstream   *CertInfo
	ClientAddr string
	RemoteAddr string
	Req        Message
	Resp       Message
	Status     int    // 0 = 无响应（失败）
	Err        string // 失败原因（人话）
}

// respSize 返回列表里展示的响应大小：优先响应字节，其次请求字节。
func (f *Flow) respSize() int64 {
	if f.Resp.BodySize > 0 {
		return f.Resp.BodySize
	}
	return f.Req.BodySize
}
