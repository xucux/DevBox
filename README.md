<div align="center">
  <img src="assets/app-icon.png" width="96" alt="DevBox 图标" />
  <h1>DevBox · 开发盒子</h1>
  <p><strong>把每天要用的开发小工具，装进一个原生桌面盒子</strong></p>
  <p>笔记 / 便签 / 剪贴板 / 局域网聊天 / 进程与端口 / 环境变量 / Git 与 SSH / 抓包代理 / AI 助手 / 翻译 / 工具箱</p>
  <p>
    <a href="https://github.com/xucux/DevBox/releases"><img src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux-0078D4?logo=windows&logoColor=white" alt="Platform" /></a>
    <img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go" />
    <a href="https://vivaui.dev/zh/components/"><img src="https://img.shields.io/badge/UI-Viva%200.6-6C5CE7" alt="Viva" /></a>
    <img src="https://img.shields.io/badge/version-0.1.4-2563EB" alt="Version" />
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-3DA639" alt="License" /></a>
  </p>
  <p><strong>简体中文</strong> · <a href="README.en.md">English</a></p>
</div>

<p align="center">
  <img src="docs/screenshots/home.png" width="860" alt="DevBox 主界面：左侧导航 + 内容区" />
</p>

---

## 这是什么

DevBox 是一个 Windows / Linux 桌面端开发者工具箱：单进程、原生 UI、无 WebView，装好就是托盘里一个常驻的小盒子，随手按 `Ctrl+Alt+N` 就能唤出便签面板。

做它的理由很朴素——日常要用的东西散在十几个网页、脚本和目录里：

- **不再开浏览器标签**：Base64、JSON、JWT、正则、进制换算这些，本地算完就走，敏感内容不出网；
- **不再翻「我到底复制过什么」**：剪贴板历史带类型识别、图片预览、一键「带入」某个工具继续加工；
- **不再为改个 Path、切个 JDK 去点系统设置**：环境变量、Hosts、Git/SSH 配置都有带备份和 diff 的图形界面；
- **同一局域网里的机器能直接聊天、发文件**，不用先架个服务器。

全部数据留在本地：没有账号、没有云端同步（WebDAV 备份是可选项，且按白名单打包）。

---

## 功能

### 日常

| 功能 | 说明 |
|---|---|
| **笔记** | 按目录管理 Markdown 文件，搜索标题与正文，支持编辑、预览、分屏和一键复制代码块 |
| **便签** | 贴在桌面上的小便签，支持置顶、转笔记；配合**迷你面板**（逐像素透明窗口）调透明度、拖到任意位置、记忆上次位置 |
| **剪贴板** | 历史记录按文本 / 链接 / 路径 / JSON / 图片 / 文件自动识别；双击预览（图片可缩放）；「带入」把内容投给工具箱继续处理；尊重系统的「不要记录」标记，可选跳过疑似敏感内容 |
| **局域网聊天** | 自动发现同网段设备，支持私聊、群聊、文件与图片传输、表情与表情包、离线消息投递；内置手机端 H5 页面，扫码即可用浏览器加入；还有一局斗地主彩蛋 |

### 系统

| 功能 | 说明 |
|---|---|
| **进程** | 进程列表（CPU / 内存 / 启动时间 / 路径）、搜索、结束进程；**文件占用查询**——反查某个 exe 或目录被谁占着 |
| **端口与路由** | 所有监听端口与对应进程、只看监听、按端口/地址/进程搜索；IPv4 路由表查看与增删（写操作走提权） |
| **环境变量** | JDK 扫描与默认版本切换、Node 的 npm 缓存与全局包目录、pnpm 全局 bin、用户级 Path 可视化增删排序、Hosts 编辑；每次写入前落快照，可预览 diff 后还原 |
| **定时关机** | 预设或自定义倒计时关机，可随时取消 |

### 开发

| 功能 | 说明 |
|---|---|
| **Git 与 SSH** | `gitconfig` 分组编辑（身份 / 行为 / 网络）、SSH 密钥生成与 ssh-agent 管理、公钥注释变徽章、私钥只读查看；`ssh config` 按块编辑，保序且只改被编辑的块，附带 GitHub / GitLab / Gitee / Bitbucket 模板 |
| **抓包代理** | 本地 HTTP/HTTPS 抓包代理（默认端口 `8888`）：开始/停止监听、最新在前的请求列表（方法 / 状态 / 耗时）、域名聚合与类型 / 状态 / 搜索过滤、General / Request / Response / Cookies 详情（JSON 缩进、gzip 解压展示）；**HTTPS 中间人解密**（自签根证书 + 按域名签发叶子证书缓存、上游证书摘要、透传域名规则、WebSocket 升级只记握手与字节数）；「系统代理」由工具条开关手动接管与还原（默认不接管，停止/退出自动还原，异常退出残留可一键还原）；「连接设备」弹窗可一键安装/移除本机根证书、导出证书、开启局域网监听并展示扫码引导页二维码（`/` 引导页、`/devbox-ca.crt` 证书下载）；导出 HAR、`Ctrl/⌘+F` 搜索、`Delete` 移除选中、域名右键（复制域名 / 只看此域名）、可选严格校验上游证书 |
| **速查手册（工具箱内）** | 已从侧栏收进工具箱卡片：Linux / Windows / Docker / Git 四类命令，JSON 承载可随包更新，支持搜索、收藏、只复制不执行 |
| **AI 助手** | OpenAI 兼容供应商配置（SSE / HTTP 可切换）、聊天、快速翻译（可改提示词）、供应商配置导入导出 |
| **翻译** | 阿里云 / 腾讯云 / DeepL 三个专业翻译引擎，凭证存系统密钥链；文本翻译（可选语向、超长文本自动分片）、历史回填；`Ctrl+Alt+T` 唤出迷你面板，`Enter` 翻译、再按一次复制并收起；变量取名把中文描述转成 camelCase / PascalCase / snake_case 等候选，带 Java 关键字与 `java.lang` 同名检查 |
| **工具箱** | 29 个工具与入口（含速查手册），涵盖编码、JSON、正则、加解密、SSL 证书、密钥与二维码生成、图像处理、ADB 和网络工具等。**对称加密/解密**支持 SM4、DES、Triple DES、AES、RC2、RC4、RC5、RC6、Blowfish、Rabbit、异或、摩斯密码、凯撒密码（ECB / CBC / CFB / OFB / CTR / GCM、PKCS#7 / 零填充 / 不填充、Base64 / Hex）；**非对称加密/解密**支持 RSA（PKCS#1 v1.5 / OAEP-SHA256）与 SM2（PKCS#8 / PKIX 密钥、C1C3C2 / C1C2C3 密文，以及 SM3 签名 / 验签与自定义用户 ID）；**PQC 加密/解密**基于 ML-KEM（FIPS 203）+ HPKE（HKDF-SHA256 / AES-256-GCM）做后量子混合加密，支持 ML-KEM-768+X25519（X-Wing，默认）、ML-KEM-768、ML-KEM-1024+P384 与 ML-KEM-1024 的密钥生成 / 加密 / 解密（Base64 / Hex，可选上下文 info）。**SSL 证书**支持检测站点证书（TLS 握手读取有效期、主机名匹配与系统信任链判定）、解析 PEM 证书及其明细、Pfx/P12 转 PEM（导出证书链 / 私钥 / 公钥）、生成自签证书（RSA / ECDSA，PKCS12 或 PEM 存储，可保存 `.pfx`）。均只在本机计算。按 `Ctrl+F`（macOS 用 `⌘F`）搜索名称、说明或分组，只有一个结果时按回车直接打开。发送 cURL 请求、检测远程端口或检测 SSL 证书时会联网。 |

### 其他

- **推荐软件**：本地 Markdown 承载的软件清单，可切换远程地址拉取更新。
- **备份**：WebDAV 上传 / 还原，按固定白名单打包，还原前给出「新增 / 覆盖 / 跳过」预览。
- **桌面集成**：系统托盘、单实例互斥、开机自启（默认关闭）、`Ctrl+Alt+N` 全局唤出迷你面板。
- **界面** 支持中英双语。点标题栏 DevBox 旁的按钮可收起或展开导航。进入「设置 → 外观」预览五套配色，选择浅色、深色或跟随系统。

---

## 截图

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/notes.png" width="440" alt="笔记 · Markdown 预览"><br><sub><b>笔记 · Markdown 预览</b></sub></td>
    <td width="50%"><img src="docs/screenshots/clipboard.png" width="440" alt="剪贴板 · 类型识别与预览"><br><sub><b>剪贴板 · 类型识别与预览</b></sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/lanchat.png" width="440" alt="局域网聊天 · 会话 / 引用 / 文件"><br><sub><b>局域网聊天 · 会话 / 引用 / 文件</b></sub></td>
    <td width="50%"><img src="docs/screenshots/process.png" width="440" alt="进程 · 列表与文件占用"><br><sub><b>进程 · 列表与文件占用</b></sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/net.png" width="440" alt="端口与路由"><br><sub><b>端口与路由</b></sub></td>
    <td width="50%"><img src="docs/screenshots/env.png" width="440" alt="环境变量 · JDK 切换"><br><sub><b>环境变量 · JDK 切换</b></sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/git-ssh.png" width="440" alt="Git 与 SSH"><br><sub><b>Git 与 SSH</b></sub></td>
    <td width="50%"><img src="docs/screenshots/tools.png" width="440" alt="工具箱 · 22 个工具"><br><sub><b>工具箱 · 22 个工具</b></sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/manual.png" width="440" alt="速查手册"><br><sub><b>速查手册</b></sub></td>
    <td width="50%"><img src="docs/screenshots/backup.png" width="440" alt="WebDAV 备份"><br><sub><b>WebDAV 备份</b></sub></td>
  </tr>
</table>

<p align="center">
  <img src="docs/screenshots/panel.png" width="190" alt="迷你便签面板" />
  <img src="docs/screenshots/settings-light.png" width="320" alt="浅色主题" />
  <img src="docs/screenshots/settings-dark.png" width="320" alt="深色主题" />
  <br />
  <sub>迷你便签面板（可调透明度 / 记忆位置） · 明暗模式 × 五套配色，均为显式三层背景（canvas / page / card）</sub>
</p>

---

## 技术栈

| 项 | 选择 |
|---|---|
| 语言 | Go 1.26+（`GOTOOLCHAIN=auto`，无需手动装版本） |
| UI | [Viva](https://github.com/vivaui/viva) v0.6.12，GPU 原生渲染，无 WebView |
| 存储 | [bbolt](https://github.com/etcd-io/bbolt)（纯 Go，无 CGO）+ 明文 JSON 配置 + Markdown 文件 |
| 网络 | `net/http` + `gorilla/websocket`（局域网聊天与手机端 H5） |
| 平台 | `golang.org/x/sys`（Win32 / Linux 系统调用），接口在 `internal/platform` 收敛 |
| 构建 | `viva build` 出 Windows GUI 发行版 + NSIS 安装包 |

选择 Viva 的代价是 Windows 后端仍标注 Experimental，好处是窗口、输入、表格虚拟化、Markdown 渲染都由框架原生提供，一个二进制、无运行时依赖。

---

## 快速开始

### 直接使用

1. 到 [Releases](https://github.com/xucux/DevBox/releases) 下载：Windows 选 `DevBox-<版本>-windows-amd64-setup.exe`（ARM64 用 `-arm64-`）或便携 zip；Linux 提供 `.deb` / `.rpm` / `.tar.gz`（amd64 与 arm64）；macOS 提供 `.dmg` / `.zip`（Apple Silicon 与 Intel）。
2. 安装包默认装到 `D:\Program Files\DevBox`；没有固定 D 盘时回落到系统 `Program Files`。
3. 卸载不会删除 `%APPDATA%\DevBox` 下的配置、笔记与聊天记录。

> 便携版直接运行 `devbox.exe` 即可，无需安装。

### 从源码构建

环境要求：Go 1.26+、`viva` CLI（仓库已用 `go.mod` 的 `tool` 指令锁定版本）。

```bash
# 环境自检（可选）
go tool viva doctor

# 全量编译 / 单测
go build ./...
go test ./...

# 热重载开发
go tool viva dev ./cmd/devbox

# 出包：开发版 + 发行版（发行版还会尝试打 NSIS 安装包）
./scripts/build.sh              # bash
.\build.cmd release -Verify     # Windows PowerShell（先跑验收再出包）
```

产物位置：开发版 `build/dev/devbox.exe`（带控制台，方便看日志），发行版 `build/release/devbox.exe`（GUI 子系统、内嵌图标），安装包 `build/release/DevBox-<版本>-windows-<arch>-setup.exe`。

---

## 项目结构

```
DevBox/
├── cmd/devbox/            # 仅装配与启动
├── internal/
│   ├── app/               # 窗口、托盘、单实例、全局快捷键、生命周期
│   ├── shell/             # 主界面骨架：侧栏导航 + 内容区 + 设置弹窗
│   ├── kit/               # 主题令牌、i18n、通用列表/表格适配、Toast
│   ├── core/              # 配置、bbolt 存储、日志、路径、handoff 投递
│   ├── platform/          # 平台抽象接口 + windows/ + linux/ 实现
│   └── feature/           # 每个功能一个子包，彼此不互相 import
├── assets/                # go:embed：i18n、速查手册 JSON、图标、表情、手机端 H5
├── docs/                  # 使用/发布文档、Viva 指南、截图
├── plan/                  # 迭代计划（含索引）
└── fixdoc/                # 故障档案（现象 / 复现 / 根因 / 方案 / 验证）
```

约定：feature 之间不互相 import，跨功能走 `internal/core/handoff` 单向投递（剪贴板的「带入」菜单就是按注册表动态生成的）；业务代码不直接调 syscall。

---

## 数据与隐私

数据根目录：Windows `%APPDATA%\DevBox`，Linux `~/.config/devbox`。

| 路径 | 内容 |
|---|---|
| `config.json` | 主配置（主题、语言、剪贴板偏好、备份设置等） |
| `notes/*.md` | 笔记正文，纯 Markdown，可用外部编辑器打开 |
| `data.db` | 剪贴板历史（bbolt） |
| `lanchat/lanchat.db` | 聊天记录与群资料 |
| `lanchat/config.json` | 聊天配置（昵称、发现端口、H5 端口等） |
| `cache/clipboard/` | 剪贴板图片缓存，可随时清空 |
| `backups/` | 配置 / 环境变量 / Git 与 SSH 的快照 |
| `logs/` | 运行日志 |

几条刻意的取舍：

- 剪贴板历史**不加密落盘**，但 WebDAV 备份默认**排除**它（要备份需显式勾选并二次确认）；
- 聊天库与聊天配置**不进备份**；
- 系统声明「不要记录」的剪贴板内容永不入库，不提供关闭开关；
- 局域网聊天链路为明文（v1），只在同一局域网内广播，UI 上有明确提示；
- 敏感文本类工具（Base64 / JSON / JWT 等）全部本地计算，不发网络请求。

---

## 已知限制

- **Windows 优先**：Viva 的 Windows 后端官方标注 Experimental，验收以 Windows 为准；Linux 保证可编译、单测通过，界面细节可能落后。
- 暂不产出 macOS 构建产物。
- 环境变量、路由表等系统级写操作只管理**用户级**，需要管理员权限的会提示提权，失败则降级为只读并说明原因。
- 局域网聊天为明文传输，不适合跨不可信网络使用。

## 路线图

- 自动更新：发布侧已定契约（`latest.json` + Ed25519 分离签名），客户端检查与安装待接入。
- Linux 端界面细节补齐与实机验收。
- 速查手册、推荐软件清单远程维护流程完善。

---

## 参与开发

仓库有三条硬约定（详见 [AGENTS.md](AGENTS.md)）：

1. 中大型迭代先写 `plan/yyyy-MM-dd-需求名称.md`，含现状 / 目标 / 数据模型 / 设计 / 验收 / 风险；
2. 每个 bug 修完必须写 `fixdoc/yyyy-MM-dd-标题.md` 并在索引表登记；
3. 文档与代码同批提交。

提交前请至少通过：

```bash
go build ./... && go test ./... && go tool viva vet ./... && go vet -tags visual ./...
```

功能包对外只暴露 `New(deps) *Feature` + `ID / Title / View` 等固定方法，新增功能请照此结构落到 `internal/feature/<name>`。

---

## 许可

[MIT](LICENSE) © 2026 好好学习，天天向上

如果这个小盒子帮你省下了几次开网页、翻目录的时间，欢迎点个 Star ⭐
