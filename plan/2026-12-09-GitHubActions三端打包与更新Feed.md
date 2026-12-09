# GitHub Actions：三端打包 + Release + latest.json 更新 Feed

> 状态：进行中（S1–S4 代码已落地；CI 未在 GitHub 上跑过，待首次真实发版验证）
> 日期：2026-12-09
> 范围：`.github/workflows/`、发版脚本的 beta 版本支持、`latest.json` 契约与密钥管理。
> 不含：桌面端「检查更新」界面（下一迭代，本文 §7 只定契约）。

---

## 1. 现状

### 1.1 构建与发布

| 项 | 现状 |
|---|---|
| CI | **完全没有** `.github/` 目录，所有构建只在本机跑 |
| 版本来源 | `viva.toml` 的 `[app] version`（唯一来源）+ `cmd/devbox/main.go` 的 `var version`，两个脚本会校验一致性 |
| Windows | `scripts/build.sh` / `build.ps1`：`go tool viva build` 出 GUI 发行版 → `makensis scripts/installer.nsi` 出 `build/release/DevBox-<ver>-setup.exe` |
| Linux | 只做交叉编译验证（D-03：仅保证能编译），**没有** tar.gz / deb 产物 |
| macOS | **从未构建过**；`scripts/build.sh` 明确拒绝 `--target darwin`，但 `viva.toml` 已经写了 `[mac] min_system = "12.0"` |
| tag | 仓库**没有任何 tag**（`git tag` 为空），发版靠本机出包后手工分发 |
| 远端 | `git@github_xucux:xucux/devbox.git`，GitHub 上**公开**（MIT，可匿名下载 Release 资产） |
| 更新检查 | **不存在**。`internal/shell/settings.go` 的「关于」只显示版本号与平台 |

现有安装包与文档化的行为（不能丢）：默认装 `D:\Program Files\DevBox`（D-28，非固定盘回落系统盘）、
重装跟随原 `InstallLocation`、安装前把运行中的 `devbox.exe` 改名挪开、`%APPDATA%\DevBox` 用户数据保留、
开始菜单必建 / 桌面快捷方式可选。

### 1.2 Viva 自带的能力（本次方案的地基）

`go tool viva` v0.6.12 已经带齐三件事，不需要自己造：

| 命令 | 能力 |
|---|---|
| `viva package` | windows `nsis`/`zip`、linux `tar.gz`/`deb`/`pkgbuild`/`rpm`、darwin `app`/`zip`/`dmg`；macOS 可选签名/公证 |
| `viva feed` | 扫描打包目录，生成 **`latest.json` + `latest.json.sig`（Ed25519 分离签名）** |
| `github.com/vivaui/viva/update` | 客户端库：`Check`（拉取+验签+版本比较）、`Download`（断点续传+SHA256）、`Install`（三平台原地替换） |

本机已实测 `viva feed`（造 3 个假包 + 真密钥），产出：

```json
{
  "schema": 1,
  "app": "dev.xucux.devbox",
  "channel": "stable",
  "latest": {
    "version": "0.2.0",
    "date": "2026-12-09T13:16:08Z",
    "notes_url": "https://github.com/xucux/devbox/releases/tag/v0.2.0",
    "assets": [
      { "os": "darwin",  "arch": "arm64", "format": "zip",
        "url": "https://github.com/xucux/devbox/releases/download/v0.2.0/devbox-0.2.0-darwin-arm64.zip",
        "size": 2048, "sha256": "9aec8a61…" },
      { "os": "linux",   "arch": "amd64", "format": "tar.gz",
        "url": "https://github.com/xucux/devbox/releases/download/v0.2.0/devbox-0.2.0-linux-amd64.tar.gz",
        "size": 2048, "sha256": "65440b6d…" },
      { "os": "windows", "arch": "amd64", "format": "nsis",
        "url": "https://github.com/xucux/devbox/releases/download/v0.2.0/devbox-0.2.0-windows-amd64-setup.exe",
        "size": 2048, "sha256": "9911fb35…" }
    ]
  }
}
```

签名文件 `latest.json.sig` 是 64 字节签名的 base64 文本（88 字符）。

**四条硬约束（实测确认，决定了方案形状）：**

1. `viva feed -version` 只接受 `major.minor.patch`（可带 `-pre` 后缀），且**必须等于归档文件名里的版本**；
2. feed 只认 `*-<version>-<os>-<arch>[-setup].(zip|tar.gz|exe)` 命名的文件，`deb`/`rpm` 一律忽略；
3. `viva package` 打 Windows NSIS 时版本必须是**纯数字点分**（`winpkg` 的 `numericVersion` 会直接报错），
   所以 `0.2.0-beta.1` **不能**用 `viva package -format nsis`，必须走现有 `makensis` 路径；
4. 更根本的是：**`viva build` 本身也拒绝预发布版本**。实测把 `viva.toml` 改成 `0.2.0-beta.1`，
   `viva build` 直接返回
   `viva.toml: [app] version: "0.2.0-beta.1" must be one to three dot-separated numbers`。
   也就是说**清单里根本写不进 `-beta.N`**，semver 后缀只能放在 git tag 上 —— 见 §3.3。

另外两条已核实的平台事实：

- `viva update.Install` 在 Windows **只接受 NSIS**（zip 不能自动装）；macOS 必须先 `codesign --verify` 通过，
  未签名的 bundle 会返回 `ErrUntrusted`；
- 官方自己的发版 workflow 用**一个 `macos-latest`（arm64）同时交叉编译 darwin/arm64 与 darwin/amd64**
  （`tools/release/build.sh` 注释：「an amd64 build on an arm64 Mac works: the Xcode tools cross-compile」），
  不需要稀缺的 `macos-15-intel` runner。且 `macos-14` 已于 2026-11-02 退役，只能用 `macos-15` / `macos-latest`。

---

## 2. 目标

1. 打 `v*` tag（或手动触发）→ Actions 自动构建 **Windows / Linux / macOS** 三端发行包 → 发布到 GitHub Release。
2. Release 里除软件包外，额外产出 **`latest.json` + `latest.json.sig`**，供桌面端主动/手动检查更新。
3. 正式版**只有 `v` 开头的正式版本 tag** 能触发；测试版走独立通道，不污染 `releases/latest`。
4. 现有 Windows 安装包行为（D-28、原地升级、数据保留）**不退化**。
5. 桌面端更新检查本迭代**只定契约**，实现在下一迭代（§7）。

---

## 3. 方案选型

### 3.1 latest.json 用哪种格式

| | A. 自造精简 JSON | B. Viva feed 原生格式（推荐） |
|---|---|---|
| 生成 | 自己写脚本枚举平台、算 sha256 | `viva feed` 一条命令 |
| 字段 | `version` / `url` / `notes` 够用 | schema/app/channel/date/assets(含 size+sha256+patches)/min_os |
| 安全 | 无签名，可被中间人替换 | Ed25519 签名，客户端验签 + 拒绝重放（`expires`） |
| 客户端 | 自己写下载、校验、解包、替换 | `update.Client` 三件事全包，Windows/macOS/Linux 都实现了 |
| 后续 | 想加「自动下载安装」时要重写一遍 | 直接 `Check → Download → Install` |

**推荐 B。** 自造 JSON 省下的只是最初 20 行生成代码，代价是下次做自动更新时全部重来；
而 Viva 的格式已经是「版本 + 每平台资产 + 校验和 + 签名」的完备模型。

### 3.2 Windows 包走哪条路

| | A. 全用 `viva package` | B. 复用现有 `build.sh` + `installer.nsi`，产物改名（推荐） |
|---|---|---|
| 安装行为 | viva 内置 NSIS 模板：丢掉 D 盘安装、运行中 exe 改名、`InstallLocation` 跟随等定制 | 完全不变，`docs/编译与发布.md` 描述的行为继续成立 |
| Windows 便携 zip | 必须 `-format nsis,zip`，顺带把安装包也换成 viva 模板 | 自己压 `build.sh` 已产出的 exe，安装包不受影响 |
| 代价 | 安装包行为退化（升级/卸载细节全变） | 产物名与 feed 期望不同，需要改名一次 |

feed 只按**文件名**分类，改名完全合法：
`DevBox-0.2.0-setup.exe` → `DevBox-0.2.0-windows-amd64-setup.exe`。

（beta 版本不是选型依据：清单版本必须纯数字，两条路都一样，见 §3.3。）

### 3.3 测试版（beta）通道

需求只规定正式版由 `v` tag 触发，测试版方案自选。

**先看约束**（§1.2 第 4 条，实测）：清单版本只能是 1–3 段数字，`0.2.1-beta.1` 写进
`viva.toml` 会让 `viva build` 当场失败。所以「清单里写 `0.2.1-beta.1`、程序自报带后缀」
这条路根本走不通，**后缀只能放在 git tag 上**。

| | B1. 预发布 tag（推荐） | B2. 独立 workflow 只出便携包 | B3. 每次 beta 抬 minor |
|---|---|---|---|
| 清单版本 | `0.2.1`（纯数字，`viva.toml` 与 `main.go` 都写它） | 同左 | `0.3.0` |
| git tag | `v0.2.1-beta.1` | 不建 Release | `v0.3.0` |
| 产物 | 与正式版同构（安装包 + 便携 zip + tar.gz + mac zip） | 只有 zip/tar.gz | 同左 |
| 客户端能升级 | 能（版本号真的变大了） | — | 能，但号段跳得厉害 |
| 辨识「这是测试版」 | Release 被标 `prerelease`，tag 带 `-beta.1` | 只能看 workflow 记录 | 只能看 Release |
| 代价 | 每个 beta 占一个 patch 号（0.2.1 → 0.2.2 → …） | 不可追溯，测试者要自己找包 | 同左 |

**推荐 B1。** 规则一句话：**清单写纯数字，后缀只上 tag；每次 beta 都占一个新的 patch 号**。

为什么必须占新号：客户端用语义化版本比较判定「有没有新版」。若两个 beta 都写 `0.2.1`，
第二个 beta 发布后老 beta 用户 `Current == Latest`，`Check` 返回「已是最新」，收不到更新。
所以 `0.2.1-beta.1` 之后的下一个测试版要用 `0.2.2` + tag `v0.2.2-beta.1`。

代价是版本号消耗快（一个小项目完全可接受），换来的是三端打包、feed、客户端比较三处语义全部正确。

---

## 4. 数据模型与地址契约

### 4.1 `latest.json`（`update.Feed`，schema=1）

| 字段 | 类型 | 本项目取值 |
|---|---|---|
| `schema` | int | 恒为 `1` |
| `app` | string | `dev.xucux.devbox`（= `viva.toml` `[app] id`，客户端用 `Config.App` 严格比对） |
| `channel` | string | `stable` 或 `beta`（客户端用 `Config.Channel` 比对，防止 stable 用户吃到 beta） |
| `expires` | time | 首期不设（never expires）；后续可加 `-valid-for 2160h` |
| `latest.version` | semver | 与清单一致（纯数字，如 `0.2.1`）；tag 上的 `-beta.1` 不进入版本号 |
| `latest.date` | time | CI 生成时刻（UTC） |
| `latest.notes_url` | https | `https://github.com/xucux/devbox/releases/tag/<tag>` |
| `latest.min_os` | map | 可选，macOS 取 `[mac] min_system`（首期手填，可后续自动化） |
| `latest.assets[]` | 数组 | 每平台一条：`os`(darwin/windows/linux) + `arch`(amd64/arm64) + `format`(zip/nsis/tar.gz) + `url` + `size` + `sha256` |

### 4.2 通道地址（关键）

| | 稳定通道 | 测试通道 |
|---|---|---|
| 客户端 `FeedURL`（**固定**） | `https://github.com/xucux/devbox/releases/latest/download/latest.json` | `https://github.com/xucux/devbox/releases/download/beta/latest.json` |
| 客户端 `Channel` | `stable` | `beta` |
| `viva feed -base-url`（**每版不同**） | `https://github.com/xucux/devbox/releases/download/v0.2.1` | `https://github.com/xucux/devbox/releases/download/v0.2.1-beta.1` |
| `latest.json` 放在哪 | 该版本自己的 Release（正式，`prerelease=false`） | 资产留在该版本 Release（`prerelease=true`），**`latest.json`+`.sig` 额外上传到固定 tag `beta` 的 Release** |
| 为什么 | `releases/latest` 只解析最新的**非 pre-release、非 draft**，正式版天然是唯一出口 | GitHub 没有「最新预发布」别名；固定 `beta` 滚动 Release 提供稳定入口 |

> ⚠️ 固定 `beta` Release **必须标记 `prerelease=true`**，否则它会抢走 `releases/latest`，
> 让稳定用户升级到测试版。CI 里写成硬规则，不靠人记得。

结果：
- 稳定用户永远只看得到正式版；
- beta 用户看的 `latest.json` 一直在 `beta` 这个固定地址，里面的资产 url 指向具体的 beta tag（可长期下载）；
- `releases/latest/download/latest.json` 是 GitHub 的 HTTPS 别名（会 302 到 `releases/download/<tag>/latest.json`），
  `update.Client` 的「只允许 HTTPS」检查不拒绝同 https 重定向。

### 4.3 Release 资产清单（每版）

| 文件 | 来源 | 进 feed |
|---|---|---|
| `DevBox-<ver>-windows-amd64-setup.exe` | `build.sh` 产 `DevBox-<ver>-setup.exe` → 改名 | ✅ `windows/amd64/nsis` |
| `DevBox-<ver>-windows-amd64.zip` | 便携版：`build/release/devbox.exe` + `README.txt` → `Compress-Archive` | ✅ `windows/amd64/zip` |
| `DevBox-<ver>-linux-amd64.tar.gz` | `viva package -target linux -format tar.gz` → 改名 | ✅ `linux/amd64/tar.gz` |
| `DevBox-<ver>-darwin-arm64.zip` | `viva package -target darwin -format zip -arch arm64` → 改名 | ✅ `darwin/arm64/zip` |
| `DevBox-<ver>-darwin-amd64.zip` | 同上 `-arch amd64`（同一台 arm64 runner 交叉） | ✅ `darwin/amd64/zip` |
| `latest.json` / `latest.json.sig` | `viva feed` | —（feed 自己） |
| `SHA256SUMS.txt` | `sha256sum` | —（人工核对用） |

`viva package` 的实际文件名用 `[app] executable`（`devbox`，小写），所以 CI 里统一改名成 `DevBox-*`，
保证三端命名一致、且仍满足 feed 的正则。

**Windows 同时有两种格式**（`nsis` + `zip`）是刻意的：便携 zip 给不想装/没有管理员权限的人，
安装包给常规用户。两者都在 feed 里，客户端选哪个由 `update.Feed.Asset()` 的 `assetRank` 决定 ——
**nsis 排 0、zip 排 1**，所以自动更新永远走安装包，不会退化成「解压覆盖 exe」。
便携 zip 不走 `viva package`（那会连安装包一起换成 Viva 的 NSIS 模板），而是直接压缩 `build.sh` 已产出的 exe。

---

## 5. Workflow 设计

### 5.1 文件划分

| 文件 | 触发 | 职责 |
|---|---|---|
| `.github/workflows/ci.yml` | `push`(main) / `pull_request` / `workflow_dispatch` | 三平台 `go build` / `go test` / `viva vet`，不产物、不发版 |
| `.github/workflows/release.yml` | `push tags: ['v*']` + `workflow_dispatch` | 打包 → 发 Release → 生成并上传 feed |

`ci.yml` 必须独立存在：release 才第一次编译的仓库，等于把发版当第一次冒烟测试。

### 5.2 release.yml 骨架

```yaml
name: release
on:
  push:
    tags: ['v*']
  workflow_dispatch:
    inputs:
      version:  { description: '版本号，如 0.2.1（测试版填下一个 patch，后缀留给 tag）', required: true }
      channel:  { type: choice, options: [stable, beta], default: stable }

permissions:
  contents: read
concurrency:
  group: release-${{ inputs.version || github.ref_name }}
  cancel-in-progress: false

jobs:
  meta:                       # 版本一致性 + 通道判定，所有 job 的前提
    outputs: version, tag, channel, prerelease
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - name: 解析 tag 与通道
        run: |
          tag="${{ inputs.version || github.ref_name }}"
          tag="v${tag#v}"
          # 正式版 = vX.Y.Z；测试版 = vX.Y.Z-...；其余一律拒绝
          case "$tag" in
            v[0-9]*.[0-9]*.[0-9]*-*) channel=beta;   prerelease=true  ;;
            v[0-9]*.[0-9]*.[0-9]*)   channel=stable; prerelease=false ;;
            *) echo "不是版本 tag：$tag（要 v0.2.1 或 v0.2.1-beta.1）" >&2; exit 1 ;;
          esac
          version="${tag#v}"
          # 铁律：tag == viva.toml == main.go，三处不一致直接停
          toml=$(sed -n 's/^[[:space:]]*version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' viva.toml | head -1)
          src=$(sed -n 's/^var version = "\([^"]*\)".*/\1/p' cmd/devbox/main.go | head -1)
          test "$version" = "$toml" || { echo "viva.toml=$toml，tag=$version" >&2; exit 1; }
          test "$version" = "$src"  || { echo "main.go=$src，tag=$version" >&2; exit 1; }
          echo "version=$version"       >> "$GITHUB_OUTPUT"
          echo "tag=$tag"               >> "$GITHUB_OUTPUT"
          echo "channel=$channel"       >> "$GITHUB_OUTPUT"
          echo "prerelease=$prerelease" >> "$GITHUB_OUTPUT"

  build-windows:  runs-on: windows-latest
  build-linux:    runs-on: ubuntu-latest
  build-darwin:   runs-on: macos-15        # arm64，交叉出 amd64

  feed:                        # 汇总 → 生成 latest.json → 发 Release
    needs: [meta, build-windows, build-linux, build-darwin]
    runs-on: ubuntu-latest
    permissions: { contents: write }
```

### 5.3 各构建 job 的关键步骤

**共同前置**：`actions/checkout@v4`（`ref` 用 `inputs.version` 或 `github.ref_name`）、
`actions/setup-go@v5`（`go-version-file: go.mod`，靠 `GOTOOLCHAIN=auto` 拉 1.26）。

**build-windows**

```bash
choco install nsis -y --no-progress          # 或把便携 NSIS 解压到 %LOCALAPPDATA%\DevBoxTools\nsis
export PATH="/c/Program Files (x86)/NSIS:$PATH"
./scripts/build.sh release --verify          # 出 GUI 版 + NSIS 安装包；--verify 跑 build/test/viva vet
mv build/release/DevBox-${VER}-setup.exe build/release/DevBox-${VER}-windows-amd64-setup.exe
build/release/devbox.exe -version > ver.txt  # GUI 子系统不挂控制台，必须重定向
grep -qF "devbox ${VER}" ver.txt

# 便携 zip：复用上面这个 exe，不用 viva package（否则安装包行为被换掉）
# Git Bash 通常没有 zip 命令，用 PowerShell 的 Compress-Archive（内部路径是相对路径，解压根目录即 exe）
mkdir -p build/portable && cp build/release/devbox.exe build/portable/
cp scripts/portable-README.txt build/portable/README.txt
powershell -NoProfile -Command "Compress-Archive -Path build\portable\* -DestinationPath build\release\DevBox-${VER}-windows-amd64.zip -Force"
```

产物：`build/release/DevBox-<ver>-windows-amd64-setup.exe`、`build/release/DevBox-<ver>-windows-amd64.zip`。

**便携 zip 里放什么**

| 文件 | 说明 |
|---|---|
| `devbox.exe` | 与安装包同一份发行版（图标、版本资源都在） |
| `README.txt` | 纯 ASCII：无需安装、数据在 `%APPDATA%\DevBox`、升级直接覆盖 exe 即可、托盘退出后再覆盖 |

不放配置文件——首次运行由程序自己建 `%APPDATA%\DevBox`，与安装版行为一致。

**build-linux**

```bash
sudo apt-get update && sudo apt-get install -y libgl1-mesa-dev xorg-dev   # viva doctor 需要
go tool viva doctor
go tool viva package -target linux -arch amd64 -format tar.gz
mv build/devbox-${VER}-linux-amd64.tar.gz build/DevBox-${VER}-linux-amd64.tar.gz
tar -xzf ... -C /tmp && /tmp/devbox -version | grep -qF "devbox ${VER}"
```

**build-darwin**（一台 arm64 runner 出两个 arch）

```bash
go tool viva package -target darwin -arch arm64 -format zip --sign-identity -   # ad-hoc 签名
go tool viva package -target darwin -arch amd64 -format zip --sign-identity -
unzip -q build/devbox-${VER}-darwin-arm64.zip -d /tmp/a
/tmp/a/DevBox.app/Contents/MacOS/devbox -version | grep -qF "devbox ${VER}"
```

**feed job（顺序敏感）**

```bash
actions/download-artifact@v4  pattern: dist-*  path: dist  merge-multiple: true
# 1) 产物清单必须齐全（缺平台就停，不能发一个残缺 feed）
ls dist | grep -c -- '-windows-amd64-setup.exe'   # =1
ls dist | grep -c -- '-linux-amd64.tar.gz'        # =1
ls dist | grep -c -- '-darwin-arm64.zip'          # =1
# 2) 生成签名 feed
go tool viva feed -dir dist \
  -base-url "https://github.com/xucux/devbox/releases/download/${TAG}" \
  -channel "${CHANNEL}" -version "${VER}" \
  -notes "https://github.com/xucux/devbox/releases/tag/${TAG}" \
  -key "$RUNNER_TEMP/update.key"
# 3) 建/取 Release（幂等：重跑不炸）
gh release view "$TAG" >/dev/null 2>&1 || gh release create "$TAG" --target "$GITHUB_SHA" \
  --title "DevBox $TAG" --generate-notes
# 4) 上传资产并核对
gh release upload "$TAG" --clobber dist/*
# 5) 测试通道：latest.json/.sig 额外推到固定 beta Release（强制 prerelease）
if [ "$CHANNEL" = beta ]; then
  gh release view beta >/dev/null 2>&1 || gh release create beta --prerelease \
    --title "DevBox beta feed" --notes "测试通道，勿手动下载" --target "$GITHUB_SHA"
  gh api -X PATCH "repos/$GITHUB_REPOSITORY/releases/tags/beta" -f prerelease=true   # 硬保证
  gh release upload beta --clobber dist/latest.json dist/latest.json.sig
fi
# 6) 正式 Release 的 prerelease 标记也要写死（beta tag 自己的 Release 也是 prerelease）
```

**密钥**：`${{ secrets.VIVA_UPDATE_KEY }}` 写入 `$RUNNER_TEMP/update.key`（`umask 077`），
job 结束随 runner 销毁。私钥**永不进仓库、不进 artifact**。

### 5.4 幂等与并发

- `concurrency.group` 按 tag 串行，`cancel-in-progress: false`：同一个 tag 重跑不会互相踩；
- 所有上传用 `--clobber`：失败重跑能补齐，不会因为资产已存在而失败；
- Release 创建前先 `gh release view`：手动触发（tag 尚未存在）与 tag 触发（已存在）走同一条代码路径。

---

## 6. 需要改的本地脚本（beta 支持）

`build.sh` / `build.ps1` 里的剥离逻辑是**防御性**的：清单版本本来就该是纯数字，
万一将来 `viva` 放宽了格式，NSIS 的 `VIProductVersion` 仍然只收数字。
`version.ps1` 则明确**不放宽**，避免把 `-beta.N` 写进清单导致打不了包。

| 文件 | 改动 |
|---|---|
| `scripts/build.sh` | 算 `ver_num` 前先剥掉 prerelease：`base=${toml_version%%-*}`，再按 3/4 段补零 |
| `scripts/build.ps1` | 同上：`$base = $TomlVersion.Split('-')[0]`，再 `Split('.')` 补零 |
| `scripts/version.ps1` | **不放宽**：仍只收三段数字（`viva build` 的硬限制），但补齐注释与提示，说明「测试版用下一个 patch 号 + tag 后缀」；`viva.toml` 写 `-beta.N` 会打不了包 |
| `scripts/installer.nsi` | 不改。`APP_VERSION` 用完整字符串（`BrandingText`/`VIAddVersionKey` 都是字符串，含 `-beta.1` 没问题），`APP_VERSION_NUMERIC` 用剥离后的数字 |
| `.gitignore` | 加 `update.key` / `*.key`（防私钥误提交） |
| `docs/编译与发布.md` | 新增「CI 发版」章节：tag 规则、通道、资产清单、失败重跑 |
| `docs/更新检查.md`（新） | `latest.json` 契约、通道地址、密钥生成/保管/轮换、客户端接入方式 |
| `assets/update-pubkey.txt`（新） | 公钥（非秘密，可入库），供后续 `go:embed` |

**私钥生成（一次性，在本机做）**

```bash
go tool viva update-keygen -private update.key -public assets/update-pubkey.txt
gh secret set VIVA_UPDATE_KEY < update.key      # 或网页里粘贴
```
`update.key` 只存密码管理器 + 本机安全位置；丢失后所有已发布版本都无法再收到更新
（`update.Config.PublicKeys` 支持多把公钥，可先发一版带新公钥的正式版完成轮换）。

**`viva.toml` 可选补充**（不影响本次验收，建议同批做）：

```toml
[windows]
publisher = "xucux"                              # 安装程序「发布者」不再是空
url       = "https://github.com/xucux/devbox"

[linux]
depends   = "libgl1, libx11-6, libxcursor1, libxrandr2, libxi6"   # 仅 deb 用；出 deb 时填
```

---

## 7. 桌面端检查更新的契约（下一迭代，本文档不定实现）

`internal/core/update` 包（新）对上层暴露：

| 项 | 契约 |
|---|---|
| 通道 | 稳定版内置 `stable` FeedURL；测试版构建用 `-ldflags -X` 或配置项切到 `beta` |
| 客户端 | `update.New(update.Config{FeedURL, PublicKeys: []ed25519.PublicKey{公钥}, App: "dev.xucux.devbox", Channel, Current: version})` |
| 手动检查 | 设置「关于」加「检查更新」按钮：`client.Check(ctx)` → 有新版则展示版本/日期/更新说明链接 |
| 主动检查 | 启动后延迟（如 30s）异步检查一次，结果只进托盘/设置页角标，**不打断用户**；设置里可关 |
| 下载 | `client.Download(ctx, asset, dir, progress)`，带进度与断点续传 |
| 安装 | Windows：`update.Install` 跑 NSIS 安装包（未签名可用，SmartScreen 会提示）；<br>macOS：要求 `codesign --verify` 通过 → **首期构建必须带 `--sign-identity -`（ad-hoc）**，否则自动安装返回 `ErrUntrusted`，只能降级为「打开下载目录让用户手动装」；<br>Linux：`update.Install` 替换 tar.gz 里的可执行文件，包管理器安装的会返回 `ErrManagedExternally` |
| 失败态 | 按项目约定：人话 + 「复制详情」，原始错误进日志 |

> 本迭代只保证「产物 + feed 正确」，桌面端 UI 不在范围内。

---

## 8. 分期

| 期 | 内容 | 完成标志 |
|---|---|---|
| S1 | `ci.yml`：三平台 build/test/vet | PR 上三个 job 全绿，且 Windows 上 `-linkmode=external` 的测试能过 |
| S2 | `release.yml` 三端打包 + Release（**先不接 feed**） | 打 `v0.1.4-beta.1` 出一个 prerelease，资产清单正确、程序自报版本正确 |
| S3 | 脚本 beta 支持（§6）+ `viva feed` 接入 + `beta` 固定通道 | 同一 tag 的 Release 多出 `latest.json`+`.sig`；`beta` Release 同步更新；`releases/latest` 未被污染 |
| S4 | 正式版跑通 `v0.2.0`，写 `docs/更新检查.md` | `releases/latest/download/latest.json` 可匿名访问、签名验签通过、version 正确 |
| S5（下一迭代） | 桌面端 `internal/core/update` + 设置页检查更新 | 另起计划 |

S2 与 S3 拆开是为了让「打包能不能成」和「feed 对不对」两类问题不同时爆。

---

## 9. 验收标准

**S1**
- [ ] PR 触发 `ci.yml`，`windows-latest` / `ubuntu-latest` / `macos-15` 三个 job 通过；
- [ ] Windows job 的 `go test -ldflags=-linkmode=external ./...` 通过（runner 自带 MinGW）；
- [ ] `go vet -tags visual ./...` 与 `go tool viva vet ./...` 在三个平台都通过。

**S2**
- [ ] `viva.toml` 与 `main.go` 已改为 `0.1.4`（纯数字），`git tag v0.1.4-beta.1 && git push origin v0.1.4-beta.1`；
- [ ] Release `v0.1.4-beta.1` 出现，`prerelease=true`，资产 5 个（win 安装包 + win 便携 zip + linux tar.gz + darwin ×2）+ `SHA256SUMS.txt`；
- [ ] 三个产物解包/运行后自报 `devbox 0.1.4`（tag 的 `-beta.1` 不进程序版本）；
- [ ] 便携 zip 解压后双击 `devbox.exe` 能启动，数据仍写 `%APPDATA%\DevBox`（与安装版同一份数据）；
- [ ] Windows 安装包能装、能覆盖升级旧版、`%APPDATA%\DevBox` 数据保留；
- [ ] `gh release view v0.1.4-beta.1 --json isPrerelease` 为 `true`。

**S3**
- [ ] Release 里多出 `latest.json` 与 `latest.json.sig`；
- [ ] `latest.json` 的 `app=dev.xucux.devbox`、`channel=beta`、`latest.version=0.1.4`、
      `assets` 恰好 5 条且每条 `size`/`sha256` 与真实文件一致；windows 同时有 `nsis` 与 `zip` 两条；
- [ ] `curl -sL https://github.com/xucux/devbox/releases/download/beta/latest.json` 与 `.sig` 可取；
- [ ] 用 `assets/update-pubkey.txt` 验签通过（写个 15 行的 `tools/feedcheck` 或 Go 测试都行）；
- [ ] `https://github.com/xucux/devbox/releases/latest` 仍指向**旧的正式版**（beta 未污染）。

**S4**
- [ ] 打 `v0.2.0`，`releases/latest/download/latest.json` 返回 200、`channel=stable`、`version=0.2.0`；
- [ ] `update.Client{FeedURL: ..., App: "dev.xucux.devbox", Channel: "stable", Current: "0.1.3"}` 能 Check 出新版本；
- [ ] `Current: "0.2.0"` 时 `Check` 返回 `(nil, nil)`（不误报）。

**通用门槛**（与本机一致）：`go build ./... && go test -ldflags=-linkmode=external ./... && go vet -tags visual ./... && go tool viva vet ./...`

---

## 10. 风险

| 风险 | 影响 | 缓解 |
|---|---|---|
| macOS 未做 Developer ID 签名/公证 | 浏览器下载的 zip 被 Gatekeeper 拦；自动安装可能 `ErrUntrusted` | 构建带 `--sign-identity -`（ad-hoc）让 `codesign --verify` 通过；Release 说明写「右键打开」或 `xattr -dr com.apple.quarantine`；后续买证书再开公证 |
| macOS runner 计费 ×10、排队 | 发版变慢 | 一个 mac job 交叉出两个 arch；release 只在 tag 时跑，PR 不上 mac（或只跑 `go build`） |
| Linux 从未真机验证（D-03） | 出包成功 ≠ 能运行（缺 GL/X11 库、字体） | Release 标注「实验性」；`viva doctor` 在 job 里跑；后续找一台 Linux 实机验收 |
| beta 的 `latest.json` 落在固定 `beta` Release | 一旦误标为正式，会抢走 `releases/latest`，稳定用户升到测试版 | CI 里 `gh api -X PATCH ... -f prerelease=true` 硬写，不靠人点；发布后用 `curl releases/latest` 断言 |
| 私钥丢失/泄露 | 丢失：老版本永远收不到更新；泄露：可被投毒 | 私钥只存 Secret + 密码管理器；`PublicKeys` 支持多把，可发版轮换；`latest.json.sig` 必须随 feed 一起上传，缺了客户端会拒 |
| 版本号三处不一致（viva.toml / main.go / tag） | 打出「界面写 0.1.3、安装包 0.2.0」的包 | meta job 硬校验，不一致直接 fail（比本地脚本更严） |
| Windows 安装包未签名 | SmartScreen 警告 | 已知现状，文档已说明；后续可接 `$WINDOWS_CERTIFICATE` 让 `viva package`/`osslsigncode` 签名 |
| `viva.toml` 版本格式 | 写 `0.2.1-beta.1` 时 `viva build` 直接失败（实测） | 清单只写三段数字；`version.cmd` 拒绝后缀并给提示；meta job 校验「tag 去掉后缀 == 清单版本」 |
| Actions 缓存/存储 | 每版 ~100–150MB × 5 资产，Release 累积 | 定期删旧 prerelease；正式版保留 |
| 便携 zip 与安装包同时在 feed 里 | 客户端若选错格式，会把安装版退化成「解压覆盖 exe」 | `update.Feed.Asset()` 的 `assetRank` 已把 `nsis` 排在 `zip` 前；验收里显式断言 `Asset("windows","amd64").Format == "nsis"` |
| `viva` 版本升级改变产物命名 | feed 收不到文件（数量不对） | feed 前用 `ls` 断言资产数量；命名不符直接 fail 而不是发半个 feed |

---

## 11. 待确认项（附推荐）

1. **测试版通道承载方式** → **推荐固定 tag `beta` 的滚动预发布 Release**（`releases/download/beta/latest.json`），
   资产本身留在各自 beta tag 的 Release 里长期可下载。备选：单独的 `feed` 分支存 json（多一个机制，不推荐）。
2. **beta 是否出 Windows 安装包** → **推荐出**（复用 `installer.nsi`，只剥版本后缀）。只出 zip 的话，
   `update.Install` 在 Windows 上根本不支持 zip（只认 NSIS），将来自动更新会断。
3. **macOS 是否出 amd64** → **推荐出**，在同一台 `macos-15`（arm64）上交叉编译，不加 runner。
   若将来交叉编译出问题，退化为只出 arm64（feed 里少一条资产，Intel 用户 Check 会得到 `ErrNoAsset`）。
4. **macOS 首期是否 ad-hoc 签名** → **推荐签**（`--sign-identity -`）。不签则 `update.Install` 必然
   `ErrUntrusted`，自动更新在 mac 上等于不可用；ad-hoc 不解决 Gatekeeper 首次拦截，但让自更新路径能走通。
5. **Linux 是否出 deb** → **首期只出 tar.gz**（feed 只收 tar.gz；deb 不进 feed，需要 `[linux] depends` 写准运行时依赖）。可作为附加资产后补。
6. **`expires` 是否设置** → 首期不设（`0`，永不过期）。理由：DevBox 发版不规律，过期会让用户突然「检查更新失败」。
   后续稳定发版后可加 `-valid-for 2160h`。
7. **Windows 便携 zip** → **已确认：放**（用户 2026-12-09 决定）。与安装包同时进 Release 与 feed；
   `README.txt` 新增在 `scripts/`，CI 压缩时带进 zip。注意客户端自动更新仍走安装包（`assetRank`），
   zip 只用于「不想装/无管理员权限」的人。
8. **公钥放哪** → **推荐 `assets/update-pubkey.txt` + 后续 `go:embed`**，同时写进 `docs/更新检查.md`。
   公钥不是秘密；私钥只进 GitHub Secret 与密码管理器。

---

## 12. 文件清单（改动一览）

**新增**
- `.github/workflows/ci.yml`
- `.github/workflows/release.yml`
- `docs/更新检查.md`
- `assets/update-pubkey.txt`（已生成，公钥 `qVREl+oV54WBMbpIniLaLTrAJja8aVbm+lpX1ncBOoo=`）
- `scripts/portable-README.txt`（随便携 zip 分发）
- （可选）`tools/feedcheck/main.go`：用 `update.Client` 对真 URL 做一次端到端校验

**修改**
- `scripts/build.sh`、`scripts/build.ps1`：NSIS 数字版本剥离 prerelease
- `scripts/version.ps1`：补注释与提示，说明测试版用「下一个 patch 号 + tag 后缀」（仍只收三段数字）
- `.gitignore`：忽略 `update.key` / `*.key`
- `docs/编译与发布.md`：新增 CI 发版章节（tag 规则、通道、资产、重跑）
- `plan/README.md`：索引加一行
- （可选）`viva.toml`：`[windows] publisher/url`、`[linux] depends`

---

## 13. 落地偏差（2026-12-09）

### 已落地

| 文件 | 说明 |
|---|---|
| `.github/workflows/ci.yml` | 新增。`version` job（清单版本一致）+ `build` 矩阵（windows/ubuntu/macos-15）；`on.workflow_call` 供 release 复用 |
| `.github/workflows/release.yml` | 新增。`gate`（复用 ci.yml）→ `meta` → 三端 build → `feed` 发布 |
| `scripts/build.sh`、`build.ps1` | NSIS 数字版本计算前剥掉 `-pre` 后缀（防御性） |
| `scripts/version.ps1` | 保持只收三段数字；补注释与提示说明测试版怎么发 |
| `scripts/portable-README.txt` | 新增，随便携 zip 分发（纯 ASCII） |
| `assets/update-pubkey.txt` | 新增，Ed25519 公钥 `qVREl+oV54WBMbpIniLaLTrAJja8aVbm+lpX1ncBOoo=` |
| `docs/更新检查.md` | 新增，latest.json 契约、通道、密钥、客户端接入 |
| `docs/编译与发布.md` | 新增「GitHub Actions 发版」章节 |
| `.gitignore` | 忽略 `/update.key`、`*.key` |

### 与计划的差异

1. **beta 版本号方案改了**（最重要）。计划原本是「清单写 `0.2.1-beta.1`，tag 同名」。
   实测发现 **`viva build` 直接拒绝预发布版本**：
   `viva.toml: [app] version: "0.2.0-beta.1" must be one to three dot-separated numbers`。
   改为「**清单写纯数字 + tag 带后缀 + 每个 beta 占一个新 patch 号**」
   （`0.2.1-beta.1` 之后下一个 beta 用 `0.2.2`）。
   原因：客户端按语义化版本比较，两个 beta 写同一版本号会导致「收不到后一个 beta」。
   代价：版本号消耗快，换来三端打包、feed、客户端比较三处语义都正确。
2. **`version.ps1` 没有放宽正则**，反而在注释里写明「不要写 `-beta.N`」——
   放宽会让用户写出打不了包的清单。
3. **新增 `gate` job**：release 复用 ci.yml，而不是在每个 build job 里重复 `--verify`。
4. **macOS 的 `codesign --verify` 改为告警不阻塞**：ad-hoc 签名不完美时不该卡住整个发版，
   手动下载安装仍可用，只影响 macOS 自动更新（本来就还没实现）。
5. **`viva doctor` 容错**：CI 没有显示器时它可能报环境警告，改成打印后继续。

### 本机验证过的

- `0.2.1` 纯数字版本在临时目录完整走通 `build.sh release`（20MB exe + 8.1MB 安装包），
  产物自报 `devbox 0.2.1`；
- 5 个真实命名的假资产跑 `viva feed`：收录 5 条，**Windows 的 nsis 与 zip 共存不冲突**；
- tag 解析逻辑（stable / beta / 拒绝 `v0.2`、`v1.2.3.4`）用 shell 逐条验过；
- 两个 workflow 的 YAML 语法用 PyYAML 解析通过。

### 还没验证的（首次发版前必须做）

- [ ] CI 还没在 GitHub 上真正跑过：`ci.yml` 在 Windows runner 上能否通过
      `-linkmode=external`（依赖 runner 自带 MinGW）；
- [ ] `choco install nsis` 在 runner 上的实际路径（脚本已做两路回退）；
- [ ] macOS arm64 runner 交叉编译 amd64 的 cgo 链路；
- [ ] `gh api -X PATCH ... -F prerelease=true` 对 `beta` 固定 Release 的实际效果；
- [ ] `releases/latest/download/latest.json` 的 302 是否被 `update.Client` 正常跟随。

**建议第一次就用 beta 走一遍全流程**（`0.2.1` + tag `v0.2.1-beta.1`），确认无误再打正式版。
