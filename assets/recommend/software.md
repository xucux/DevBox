# 推荐软件

> 内置列表随版本发布；可在「推荐软件」页从远程更新。安装命令以 Windows 为主，Linux 备选写在括号里。

## 开源项目

### Motty

- SSH/SFTP、端口转发、VNC/RDP、AI 助手与 MCP 集于一个原生窗口；Go + Viva 构建，无 WebView。
- 地址：[github.com/t8y2/motty](https://github.com/t8y2/motty)

### dbx

- 轻量跨平台数据库客户端，支持 MySQL、PostgreSQL、SQLite、Redis、MongoDB、达梦等 100+ 数据库；提供桌面端、Docker、CLI，内置 AI 助手与 MCP Server。
- 地址：[github.com/t8y2/dbx](https://github.com/t8y2/dbx)

### OpenIdea

- 用 Rust 重写的 IntelliJ 风格 IDE：IDEA 键位、工具窗口、全局搜索，编辑器、代码洞察、调试器、Git、终端、数据库与 HTTP 客户端，支持 60+ 语言。
- 地址：[github.com/l0ng-ai/openidea](https://github.com/l0ng-ai/openidea)

### i-code

- 本地 AI 网关与 CLI 配置管理中心：供应商 API 代理、故障路由切换。
- 地址：[github.com/xucux/i-code](https://github.com/xucux/i-code)

### Clash Verge Rev

- 基于 Tauri 的现代代理客户端，覆盖 Windows、macOS 与 Linux。
- 地址：[github.com/clash-verge-rev/clash-verge-rev](https://github.com/clash-verge-rev/clash-verge-rev)

### FluxDown

- Rust 驱动的多协议下载管理器：HTTP/FTP/BitTorrent 磁力链接、HLS/DASH 流媒体，智能多线程加速与浏览器无缝集成，无广告。
- 地址：[github.com/zerx-lab/FluxDown](https://github.com/zerx-lab/FluxDown)

## 终端与 Shell

### Windows Terminal

- 多标签、GPU 渲染、可自定义配色。
- 安装：`winget install --id Microsoft.WindowsTerminal -e`

### PowerShell 7

- 跨平台、并行管道、更好的错误信息。
- 安装：`winget install --id Microsoft.PowerShell -e`

### Starship

- 跨 shell 的提示符，显示 Git 分支与耗时。
- 安装：`winget install --id Starship.Starship -e`

## 开发工具

### Visual Studio Code

- 轻量编辑器，插件生态完整。
- 安装：`winget install --id Microsoft.VisualStudioCode -e`

### Git

- 版本控制；Windows 版自带 Git Bash。
- 安装：`winget install --id Git.Git -e`

### Go

- 单二进制、内置测试与竞态检测。
- 安装：`winget install --id GoLang.Go -e`

### Node.js LTS

- 前端与脚本运行时。
- 安装：`winget install --id OpenJS.NodeJS.LTS -e`

### pnpm

- 节省磁盘的包管理器。
- 安装：`corepack enable && corepack prepare pnpm@latest --activate`

## 命令行增强

### ripgrep

- 比 grep 快的递归搜索。
- 安装：`winget install --id BurntSushi.ripgrep.MSVC -e`

### fd

- 友好的 find 替代品。
- 安装：`winget install --id sharkdp.fd -e`

### jq

- 命令行 JSON 处理。
- 安装：`winget install --id jqlang.jq -e`

### bat

- 带语法高亮的 cat。
- 安装：`winget install --id sharkdp.bat -e`

## 系统与网络

### 7-Zip

- 开源压缩工具。
- 安装：`winget install --id 7zip.7zip -e`

### Wireshark

- 抓包与协议分析。
- 安装：`winget install --id WiresharkFoundation.Wireshark -e`

### Everything

- 秒级文件名搜索（NTFS 索引）。
- 安装：`winget install --id voidtools.Everything -e`

## 容器

### Docker Desktop

- 本地容器与 Compose。
- 安装：`winget install --id Docker.DockerDesktop -e`

### Podman Desktop

- 无守护进程的容器替代方案。
- 安装：`winget install --id RedHat.Podman-Desktop -e`

## 安全提示

- 从官方源或包管理器安装，避免第三方“绿色版”。
- 安装前确认发布者与签名；升级后留意权限请求变化。
