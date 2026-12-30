# AGENTS.md — DevBox 开发规约

> 本文件是本仓库的**强制约定**，任何人和任何 AI 助手在动手前先读它。
> 需求原文见 `概念文档.md`；迭代计划见 `plan/`；故障档案见 `fixdoc/`。

---

## 1. 项目定位

DevBox（开发盒子）：Windows / Linux 桌面端开发者工具箱，单进程、原生 UI、无 WebView。

| 项 | 结论 |
|---|---|
| 语言 | Go 1.26+（`go.mod` 声明，`GOTOOLCHAIN=auto` 自动拉取） |
| UI | [Viva](https://github.com/vivaui/viva) v0.6.x，GPU 原生，无 WebView |
| 组件文档 | https://vivaui.dev/zh/components/ |
| 模块路径 | `github.com/xucux/devbox`（若换仓库地址，全局替换） |
| 主程序 | `cmd/devbox` |
| 目标平台 | Windows 10/11 为主（**Viva Windows 后端官方标注 Experimental**），Linux 为兼容目标 |
| 数据目录 | Win `%APPDATA%\DevBox`；Linux `$XDG_CONFIG_HOME/devbox` |

---

## 2. 不可协商的三条流程

1. **中大型迭代先写计划**：动代码之前，在 `plan/` 下新建
   `yyyy-MM-dd-需求迭代名称.md`（例：`2026-12-05-P0工程骨架与平台能力验证.md`），
   写清「现状 → 目标 → 数据模型 → 前后端/模块设计 → 分期 → 验收 → 风险 → 待确认项」。
   计划文档里的**待确认项必须给推荐方案**，不要只抛问题。
   界面相关的迭代如果出了设计稿，放在 `plan/design/` 下（见 §3），并在计划文档里用相对路径
   （`design/yyyy-MM-dd-设计名称.miora`）引用。
2. **每个 bug 留档**：修完必须写 `fixdoc/yyyy-MM-dd-简短标题.md`（现象 / 复现 / 根因 / 方案 / 验证 / 影响面），
   并在 `fixdoc/README.md` 索引表加一行。**没有留档的修复视为未完成。**
3. **文档与代码同批提交**：改了行为就改对应计划文档/手册 JSON，别让文档过期。

小改动（改文案、调间距、单行修复）不必写计划，但修复仍要进 `fixdoc/`。

---

## 3. 目录结构（不得随意加层）

```
DevBox/
├── cmd/devbox/main.go          # 仅做装配与启动，不写业务
├── internal/
│   ├── app/                    # 窗口、托盘、单实例、全局快捷键、应用生命周期
│   ├── shell/                  # 主界面骨架：左侧导航 + 内容区、mini 面板容器
│   ├── kit/                    # 主题令牌、i18n、通用列表/表格适配、Toast、错误提示
│   ├── core/                   # 配置读写、bbolt 存储、日志、路径、错误类型
│   ├── platform/               # 平台抽象接口（platform.go）+ windows/ + linux/
│   ├── mcpkit/                 # MCP 协议客户端（三传输 + 工具/资源/提示词），纯标准库、无 UI
│   ├── aiagent/                # 大模型请求与工具循环（openai/anthropic 两族）+ 机器人运行时
│   └── feature/                # 每个功能一个子包，见 §5
├── assets/                     # go:embed：i18n json、manual json、software.md、图标
├── plan/                       # 迭代计划（含 README 索引）
│   └── design/                 # 设计稿：miora 源文件（*.miora）与导出的 svg/html 设计图
├── fixdoc/                     # 故障档案（含 README 索引）
└── viva.toml
```

规则：
- **feature 之间不允许互相 import**。跨功能通信走 `internal/core/handoff`（见 §6）或 `kit` 公共件。
- **业务代码不直接调 Win32/Linux syscall**，一律走 `internal/platform` 接口；平台实现用 build tag 分文件。
- **`internal/mcpkit` / `internal/aiagent` 是「被多个 feature 用的库包」，不是 `utils`**：
  前者只放 MCP 协议（三传输、JSON-RPC、工具调用），后者只放模型请求与工具循环；两者都
  **不许 import `viva/ui`**，也不许 import 任何 `internal/feature/*`。跨 feature 需要同一种能力时先看是不是这两类；
  纯工具函数优先留在用它的那个 feature 里，别再造一层。
- **`internal/platform` 只准依赖 `golang.org/x/sys` 与标准库**。需要 Viva 能力的封装另起子包
  （已有 `platform/caps`、`platform/clip`）：同一个包内同时 import `viva/app` 与 `x/sys/windows` 时，
  Go 1.27 的 PIE 测试二进制会在 init 阶段以 `0xffffffff` 退出——
  `fixdoc/2026-12-06-平台包测试二进制异常退出.md`。违反这条会让 `go test ./...` 整个挂掉。
- 不在 `internal/` 里放 `utils`、`common` 这类无边界包。
- **设计文件落 `plan/design/`**：miora 设计源文件（`*.miora`）以及导出的 `*.svg` / `*.html` 设计图
  一律放 `plan/design/`，命名 `yyyy-MM-dd-设计名称`。不得把 `.miora` 或设计图散落在仓库根目录、
  `build/` 等临时目录；对应计划文档里引用时写 `design/...`（同目录相对路径）。

---

## 4. Viva 开发铁律（踩坑即补到这里）

> 框架完整写法（布局、标识、输入、文本、浮层、无头测试）见 **`docs/viva-guide.md`**
> （由 `viva init` 生成，v0.6.12 版，853 行）。本节只记项目级铁律与踩过的坑。

1. **状态归 model**：页面函数 `func (m *model) page(c ui.C)` 只读状态、声明界面；
   状态只在窗口线程写。后台 goroutine 通过 `Invalidator.Post(func(){...})` 回写，或直接用 `ui.Effect`。
2. **`Clicked()` 是一次性的**：只在递送该次点击的那一遍绘制为真，必须在**声明处**读取，
   不能存下来下一帧再判断。
3. **列表循环必须 `c.Key(...)` / `c.KeyInt(id)`**，否则过滤/排序后焦点与点击会串行；叶子元素（`Text`/`Icon`/`Spacer`）不接受命名。
4. **`Scroll` / `List` / `Tree` / `Table` 不要声明在 `ui.Memo` 里**；滚动状态每帧重新取，不要缓存指针。
5. **窗口线程不阻塞**：文件扫描、HTTP、进程枚举全部放 goroutine + `Post`；`Post` 有 256 条上限，流式场景要合并节流。
6. **禁用 `Select`/`Choice`/`Tabs` 用 `if` 包起来**，链式 `.Disabled()` 对 `Choice` 无效。
7. **虚拟化优先**：进程表、剪贴板历史、速查手册条目一律用 `ui.Table` / `ui.List`，禁止一次性声明上千行。
8. 主题颜色只从 `c.Theme()` 令牌取，禁止在页面里写死 hex；需要扩展时在 `kit/theme.go` 增加令牌。
9. 新增平台相关代码，先改 `internal/platform/platform.go` 接口，再写三个实现，**缺一个平台就编译不过**（借编译器兜底）。
10. **`ui.Button` 的文字居中，`Justify(ui.Start)` 对它不生效**。侧栏导航、列表行这类「左对齐 + 选中高亮」的条目用
    `Row + Hit(ui.ID(cc), label) + Hover(ui.Look{}) + Background + Clicked()`，行必须 `c.KeyInt(...)`；
    代价是不进 Tab 焦点链，与 keymap 一起补。
    同理，**`Button` 的尺寸有下限**：`Small().IconOnly()` 与 `XSmall().IconOnly()` 实测都是 32×32，
    塞进比它窄的槽位（便签面板那条 16px 的动作列）会横向溢出盖住正文——这种地方用
    `Row().Size(12,16).Hit(...)` + `ui.Icon(...).Size(11,11)` 自绘，别硬塞按钮
    （`sticky/panel.go` 的 `cell`）。
11. **逐像素透明窗口（`Config.Transparent`）的根容器必须自带底色**，alpha 由自己的透明度设置驱动。
    只给子元素画半透明底色会导致「内边距/间隙永远透明，100% 也不不透明」——`fixdoc/2026-12-06-迷你面板透明度无法到100.md`。
12. **`WindowCustomTitlebar` 在 Windows/Linux 上由框架自绘「最小化/最大化/关闭」三颗按钮，无法关闭绘制**；
    面板类无边框窗口要「能拖动又不要按钮」，用 `TitlebarHeight: 1` + `WindowControls` 全透明样式把它压掉。
    别改用 `WindowFrameless`——那条路径下移动区域不生效，窗口就拖不动了——`fixdoc/2026-12-06-面板右上角出现窗口按钮.md`。
13. **`ui/imagepreview` 的画布是固定尺寸，弹窗总高 = `Spec.Height` + 约 132**（标题/缩放工具条/内边距），
    而框架对超高弹窗只裁不缩：窗口 560 高时用 720×480，那排「适应/实际大小」按钮会被顶到窗外。
    画布尺寸要按 `c.Bounds()` 收小（见 `clipboard.previewViewSize`）。
14. **`Checkbox` / `Switch` / `Toggle` 绑定的值不是在点击当帧就写回的**：`base.CheckboxBase` 的文档写明
    「*value 在 `Clicked`/`Changed` 被第一次读取时才写，否则等本帧绘制结束」。所以「声明完立刻比较」的写法
    （`before := x; Checkbox(&x); if x != before {...}`）恒为 false —— 表现为开关勾了、状态文字变了，
    但**没有触发任何副作用**（引擎不启动、配置不落盘），重启后才生效。
    正确写法：`if ui.Checkbox(c, &x, label).Clicked() && x != before { ... }`；
    连同规则：**先落盘（可能清 `errText`）、后启停引擎**，否则启动失败的原因会被清掉——
    `fixdoc/2026-12-07-局域网聊天开关勾了不生效.md`。
15. **任何 `os/exec` 起控制台子进程都必须套 `platform.HideConsole(cmd)`**。发行版是 GUI 进程（`-H windowsgui`），
    Windows 会给每个控制台子进程新开窗口，哪怕只活 100ms 也闪一下；扫描类循环里就是连闪
    （`fixdoc/2026-12-07-环境变量页控制台闪烁.md`）。更好的做法是**能不起子进程就不起**：
    版本号一类信息优先读安装目录里的元数据（如 JDK 的 `release` 文件）。
    `explorer /select`、`xdg-open` 这类不创建控制台，无需处理。
16. **`ui.TextArea` 没有 `Submitted()`，Enter 会被平台直接写成换行，也不会进 `ui.Shortcut`**
    （无 Primary/Control/Alt 的键在输入框内被跳过）。想让聊天框「Enter 发送」，只能在声明
    TextArea 后比较文本：换行数只多一个、且删掉它正好等于上一帧，就视为 Enter
    （`lanchat.enterSendAt`）。`Ctrl+Enter` 要当「真换行」时，保留页面级
    `ui.Shortcut(c, ui.Primary, "enter")` 但**不要让它发送**：框架会把 Primary+Enter 先交给
    页面快捷键（`app/driver.go` 在文本系统之前问应用），命中后平台就不插换行了，得自己
    `editor.Insert("\n")` 补回来（`lanchat.insertInputNewline`）；不注册这条快捷键就直接删掉，
    让平台按普通 Enter 插换行即可，但那样它会被上面的 Enter 识别当成「发送」。
    「上一帧」必须真的是上一帧：输入框绑 **`ui.Field`**（@ 提及要读光标）时，`Field.Text()`
    读的就是编辑器，平台在**帧一开始**就把按键写进去了，声明前后各读一次拿到的是同一份文本——
    自己缓存上一帧结束时的快照（`lanchat` 的 `f.inputSeen`）才比得出来，否则表现为「Enter 只换行不发送」
    （`fixdoc/2026-12-11-聊天Enter发送失效.md`）。绑 `*string` 时框架在声明那一刻才把编辑器写回字符串，
    声明前读到的天然是上一帧的值，不用缓存。
    别为了 Enter 发送把 TextArea 换成 TextField——粘贴多行文本会被折叠成一行。
17. **像素级用例要么放 `//go:build visual`，要么在渲染器缺失时 skip**。`headless.Image()` 在没有
    离屏渲染器的机器上返回 `headless.ErrNoRenderer`（Linux 的 CI 没有 Vulkan、macOS 的渲染器只链进
    `-tags vivahead` 的构建），直接 `t.Fatal` 会让 `go test ./...` 在 Linux/macOS 上恒红。
    默认测试里要看像素的用例（`internal/app/panel_chrome_test.go`）走 `openHeadless` + `frameImage`，
    这两个 helper 会对该错误 `t.Skip`——`fixdoc/2026-12-09-像素测试在无渲染器平台失败.md`。
18. **`text.Editor` 的 `Caret()` / `Selection()` / `MoveTo()` / `SetSelection()` 全是 rune 下标，
    而字符串切片、`const s = "很长的中文 "` 这类偏移是字节下标**。两者混用会在中文后面切在 UTF-8 中间：
    表现为「光标莫名其妙跳到半个字之后」「替换 @ 昵称时插到字中间」。消息中间插入 @ 提及、
    链接识别这类「按光标位置改文本」的功能，一律「读到 rune 下标 → 先换算成字节再切片 →
    写回前把字节位置换算回 rune」（`lanchat.mention.go` 的 `byteIndex` 与 `applyMention`）。
    另外 `Field.SetText` 会把光标放到末尾，需要保留位置时必须在它之后显式 `MoveTo`。
19. **`ui.Box` 不许进 model 字段，也不许跨帧传给 goroutine**：它只是「这一次绘制里第 i 个节点」的句柄，
    框架在 `Frame.Begin` 就把 `gen++` 了，下一帧读它要么 panic（`Box is used after its paint`）、
    要么拿到的矩形是零值（`Rect` 是布局阶段写的，声明阶段还没量）。
    更关键的是 `go tool viva vet ./...` 会把它判为 `kept-context` 直接退出码 1——
    这条检查在 CI 的 Windows / Linux / macOS 三条 job 上都跑，本地不跑 vet 就只会在 CI 上炸。
    正确做法：**要在元素自己的矩形上画东西，就挂 `Draw` / `DrawOver`**（`d.Rect` 是这一帧布局后的真实矩形，
    且处在元素的裁剪区内）；只是「把 Box 传下去用一次」，就作为**参数**传给同一次绘制的辅助函数
    （如 `lanchat` 的 `menuAnchor *ui.Box`）。跨帧只留普通数据（`gfx.Rect`、`gfx.ID`、bool）——
    `fixdoc/2026-12-12-祝福动画跨帧持有Box导致vet失败.md`。

---

## 5. feature 契约

每个功能包对外只暴露一个构造器和一个实现：

```go
// internal/feature/<name>
func New(deps Deps) *Feature        // deps: 配置/存储/平台/i18n/日志/Invalidator
func (f *Feature) ID() string        // 稳定标识，用于路由与 handoff，不得改名
func (f *Feature) Title() string     // 已按当前语言返回
func (f *Feature) View(c ui.C)       // 内容区
func (f *Feature) OnShow() / OnHide() // 可选：启动/停止后台轮询
```

- 需要托盘菜单项、快捷键、后台循环的，在 `internal/app` 注册表里登记，feature 不自己碰托盘。
- 功能页必须有空态、加载态、错误态三种呈现，错误要给人话 + 「复制详情」。

---

## 6. 跨功能联动

`internal/core/handoff` 提供单向投递：

```go
handoff.Send(target FeatureID, p Payload) // Payload{Kind, Text, Meta}
```

典型链路：剪贴板条目 →「带入 Base64」→ `tools` 页接收 → 自动填入并聚焦。
工具页实现 `handoff.Receiver` 即自动出现在剪贴板的「带入」菜单里（菜单项由注册表生成，
**不要**在剪贴板代码里硬编码工具列表）。

---

## 7. 平台差异

- 文件命名：`process_windows.go` / `process_linux.go` / `process_darwin.go`，接口在 `platform.go`。
- 🔴 **文件名后缀本身就是 build 约束，`//go:build linux` 拦不住 `_linux.go` 的隐式限制**：
  `fileperm_linux.go` 就算写 `//go:build !windows`，darwin 上也照样不参与编译。
  想覆盖「所有 Unix」，文件名得去掉 OS 后缀（`fileperm_unix.go` + `!windows`），
  或另写 `_darwin.go`——`fixdoc/2026-12-09-macOS平台层缺失导致门禁失败.md`。
- macOS 的平台层是**exec 级实现**（`ps` / `lsof` / `netstat` / `launchctl` / `ioreg`），
  不引 cgo，符合 §3 的「只依赖 x/sys 与标准库」。能力边界要照实告知用户，别装作和 Windows 一样：
  取色不支持；环境变量写在 launchd 域（重启失效、无整机级）；端口表非 root 只看到自己的进程；
  路由表没有 metric；定时关机需要 root。
- 条件渲染：`WindowsFileExplorerRestart` 工具仅 Windows 出现在工具列表；实现方式为
  `platform.Capabilities().ExplorerRestart`，Linux 返回 false 而**不是**用 build tag 藏 UI 代码
  （UI 层保持单一代码路径，便于测试）。
- 需要管理员权限的操作（路由表增删、系统级 Path、部分进程操作）：
  统一走 `platform.Elevate(args)` 提示，失败时降级为只读并给出原因，禁止静默失败。

---

## 8. 常用命令

```bash
# 环境（本机已就绪，见 docs/环境记录.md）
viva doctor                     # 环境自检
viva dev ./cmd/devbox           # 热重载开发（需 viva CLI 在 PATH，否则写全路径）

# 日常
go build ./...                  # 全量编译（两个平台实现都要过）
go test ./...                   # 单测（解析器必须有 golden case）
go tool viva vet ./...          # 框架静态检查（循环缺 Key 等），版本随 go.mod 的 tool 指令锁定
go vet -tags visual ./...       # 带 visual tag 的截图工具也要编译通过，否则会悄悄腐烂

# 出包（详见 docs/编译与发布.md）
./scripts/build.sh              # 开发版 build/dev + 发行版 build/release（带图标、无控制台）
./scripts/build.sh --verify     # 先跑下面的验收门槛，再出包
./scripts/build.sh release      # 发行版 + 安装包 build/release/DevBox-<版本>-windows-<arch>-setup.exe（arm64 需 NSIS 3.10+）
# Windows 上等价的 PowerShell 版（功能一致，可双击）：
.\build.cmd                     # = scripts\build.ps1 all
.\build.cmd release -Verify     # 只出发行版并先验收
.\build.cmd release -NoInstaller  # 只出 exe，不打 NSIS 安装包
.\version.cmd                   # 交互式改版本号（同步 viva.toml 与 cmd\devbox\main.go）
go run tools/brandgen/main.go   # 重新生成 assets/app-icon.png（像素风图标，改调色板或变体时）
go run tools/icogen/main.go assets/app-icon.png build/release/app.ico  # 安装包图标（自动生成，一般不用手跑）
```

安装包需要 `makensis`：查找顺序 `$MAKENSIS` → PATH → `%LOCALAPPDATA%\DevBoxTools\nsis\makensis.exe`，
都没有就跳过安装包并提示（不算失败）。`scripts/installer.nsi` 里的路径**只能写反斜杠的
Windows 相对路径**（相对 `scripts\`），写 `../build/...` 或绝对路径都会 "no files found"。

CI/本地验收的最低门槛：`go build ./... && go test -ldflags=-linkmode=external ./... && go vet -tags visual ./... && viva vet`。

发版铁律：`viva.toml` 的 `[app] version` 是唯一版本来源，`cmd/devbox/main.go` 的 `var version`
必须与之一致（`scripts/build.sh` 会拦），发行版的图标来自 `viva.toml` 的 `[app] icon`，
安装包版本按 `a.b.c.d` 补齐（D-28：默认装到 `D:\Program Files\DevBox`，D: 不是固定盘时回落系统 Program Files）。

`[app] version` **只能写 1–3 段纯数字**：写 `0.2.1-beta.1` 会让 `viva build` 直接失败
（`must be one to three dot-separated numbers`），Windows 安装包的 `VIProductVersion` 也只收数字。
测试版的做法是「**占下一个 patch 号 + 后缀只上 git tag**」：清单写 `0.2.2`，tag 打 `v0.2.2-beta.1`，
CI 据此走 beta 通道。两个 beta 不能用同一个版本号——客户端按语义化版本比较，会认为「版本没变」。
发版流程见 `docs/编译与发布.md` 的「GitHub Actions 发版」，feed 契约见 `docs/更新检查.md`。

---

## 9. 编码约定

- 错误：`fmt.Errorf("读取 %s 失败: %w", path, err)`；对用户展示走 `kit.Humanize(err)`，原始错误进日志。
- 日志：`log/slog`（Viva `diagnostics` 可对接），字段用 `feature`、`op`、`path`、`pid`。
- 配置结构体字段加 `json` tag，**新增字段必须带默认值**，保证旧配置文件可读（配置迁移写在 `core/config/migrate.go`）。
- 时间统一 `time.Time`，落盘 RFC3339；展示用本地时区。
- 不引新依赖除非：纯 Go、无 CGO 新要求、体积收益明确。SQLite 之类重依赖禁止（用 bbolt）。
- 密钥/Token 优先 `app.StoreSecret`（系统密钥链）；必须落文件时用 `0600` 且不入备份包（WebDAV 备份需排除并提示）。

---

## 10. 已确认的外部契约

| 契约 | 位置/版本 | 备注 |
|---|---|---|
| i-code 供应商导出包 | `ProviderExportData` v1.1，JSON + base64 | 详见 `plan/2026-12-05-AIChat与供应商配置.md` |
| SSH 配置模型 | 参考 `D:\ProjectApp\windows_tool` 的 `SshConfig` / `SshKey` | 保留 Host/User/Hostname/Port/IdentityFile/注释 |
| 速查手册 | `assets/manual/<组>.json` | 与程序一起打包，支持数据目录覆盖 |

---

## 11. 提交规范

`<type>(<scope>): <一句话>`，type ∈ feat/fix/refactor/docs/chore；scope 用 feature ID（如 `clipboard`、`aichat`）。
一次提交只做一件事；修 bug 的提交同时带上 `fixdoc/` 文档。

---

## 12. 决策记录

产品层面的分叉决策（做/不做、做到什么程度）一律记在 **`docs/决策记录.md`**，编号 `D-xx`，只追加不改写；
计划文档引用编号（如「见 D-01」），**不要在两处各写一套结论**。推翻旧决策 = 新增一条 + 旧条标记「已被 D-xx 取代」。
