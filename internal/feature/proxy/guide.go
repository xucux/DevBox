package proxy

import (
	"fmt"
	"html"
	"strings"
)

// caGuidePage 是手机/其它设备扫码打开的证书安装引导页：由代理端口直接提供
// （不需要先配代理），页面上有证书下载链接与代理地址填写说明。
func caGuidePage(hostHeader string, port int, hasCert bool, fingerprint string) string {
	esc := html.EscapeString
	addr := hostHeader
	if strings.TrimSpace(addr) == "" {
		addr = fmt.Sprintf("本机 IP:%d", port)
	}
	var certBlock string
	if hasCert {
		certBlock = fmt.Sprintf(`
    <p class="lead">点击下载根证书（DevBox Capture CA）：</p>
    <p><a class="btn" href="/devbox-ca.crt" download="devbox-ca.crt">下载根证书 devbox-ca.crt</a></p>
    <p class="fp">SHA-256 指纹：%s</p>`, esc(fingerprint))
	} else {
		certBlock = `<p class="warn">根证书尚未生成：请先在 DevBox 的抓包代理里开始抓包（或打开「连接设备」）后再刷新本页。</p>`
	}
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>DevBox 证书安装引导</title>
<style>
  body { font: 15px/1.7 -apple-system, "PingFang SC", "Microsoft YaHei", sans-serif; margin: 0; padding: 24px 18px 48px; background: #f5f7fc; color: #14171c; }
  main { max-width: 560px; margin: 0 auto; background: #fff; border: 1px solid #dde3f2; border-radius: 14px; padding: 20px 20px 24px; }
  h1 { font-size: 19px; margin: 0 0 6px; }
  h2 { font-size: 15px; margin: 22px 0 6px; }
  .lead { margin: 14px 0 8px; color: #3b4250; }
  .btn { display: inline-block; padding: 10px 16px; border-radius: 10px; background: #4a67f4; color: #fff; text-decoration: none; font-weight: 600; }
  .fp { font-size: 12px; color: #6b7484; word-break: break-all; }
  code { background: #eef2fb; padding: 2px 6px; border-radius: 6px; }
  ol { padding-left: 20px; margin: 6px 0; }
  li { margin: 4px 0; }
  .warn { background: #fff7e6; border: 1px solid #f3d28b; border-radius: 10px; padding: 10px 12px; }
  .note { font-size: 12.5px; color: #6b7484; }
</style>
</head>
<body>
<main>
  <h1>DevBox 抓包代理 · 证书安装引导</h1>
  <p class="note">当前代理地址：<code>%s</code>（手机与电脑需连同一个 Wi-Fi，并在 DevBox 的「连接设备」里开启「允许局域网设备连接」）</p>
%s
  <h2>Android</h2>
  <ol>
    <li>Wi-Fi → 修改网络 → 代理选「手动」，主机与端口填上面的代理地址。</li>
    <li>下载并安装上面的证书：系统设置里搜索「证书」→ 安装 CA 证书（不同厂商入口名称略有差异）。</li>
  </ol>
  <h2>iOS</h2>
  <ol>
    <li>Wi-Fi → 配置代理 → 手动，主机与端口填上面的代理地址。</li>
    <li>用 Safari 打开本页并下载安装描述文件（设置 → 已下载描述文件 → 安装）。</li>
    <li>再到「设置 → 通用 → 关于本机 → 证书信任设置」，为本证书开启「完全信任」。</li>
  </ol>
  <h2>电脑</h2>
  <ol>
    <li>把系统代理或浏览器代理设为上面的代理地址。</li>
    <li>安装并信任上面的根证书（Windows 可双击证书 → 安装到「受信任的根证书颁发机构」）。</li>
  </ol>
  <p class="note">抓包内容包含 Cookie、Authorization 等敏感信息，只保存在 DevBox 内存里，退出即清空。不抓包时请在「连接设备」里移除本机对该根证书的信任。</p>
</main>
</body>
</html>
`, esc(addr), certBlock)
}
