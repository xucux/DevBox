# DevBox 升级包构建脚本（Windows）
#
# 先走一遍发行版构建（含 NSIS 安装包），再把安装包封装成可直接分发的升级 zip：
#
#   build\release\DevBox-<版本>-upgrade.zip
#     ├─ DevBox-<版本>-windows-<arch>-setup.exe   NSIS 安装包（原地升级，保留用户数据）
#     ├─ upgrade.cmd               双击启动安装程序
#     ├─ README.txt                升级步骤与静默参数
#     └─ SHA256SUMS.txt            文件校验和
#
# 用法：
#   .\build-upgrade.cmd                  # 先构建 release + 安装包，再打包
#   .\build-upgrade.cmd -Verify          # 构建前跑全量验收
#   .\build-upgrade.cmd -SkipBuild       # 复用 build\release 里已有的安装包
#   .\build-upgrade.cmd -Arch arm64      # 指定架构（默认按宿主 PROCESSOR_ARCHITECTURE 推断）
#
# 需要 makensis（查找顺序同 build.ps1）；找不到时不能生成升级包，脚本会给出安装提示。
# 升级包依赖安装程序自身的原地升级能力：跟随原安装位置、保留 %APPDATA%\DevBox。

[CmdletBinding()]
param(
    # 复用 build\release 里已有的安装包，不重新编译
    [switch]$SkipBuild,

    # 构建前跑 go build / test / vet / viva vet
    [switch]$Verify,

    # 目标架构：留空按宿主 PROCESSOR_ARCHITECTURE 推断（ARM64 → arm64，其余 amd64）
    [string]$Arch = ''
)

$ErrorActionPreference = 'Stop'

if ([string]::IsNullOrWhiteSpace($Arch)) {
    if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { $Arch = 'arm64' } else { $Arch = 'amd64' }
}
if ($Arch -ne 'amd64' -and $Arch -ne 'arm64') {
    throw "不支持的架构：$Arch（只支持 amd64 或 arm64）"
}

try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch { }

$Root = Split-Path -Parent $PSScriptRoot
Push-Location $Root
try {

function Get-TomlValue {
    # 只解析本脚本用到的 [app] version = "x.y.z"。
    param(
        [Parameter(Mandatory)][string]$Path,
        [Parameter(Mandatory)][string]$Key
    )
    $pattern = '^\s*' + [regex]::Escape($Key) + '\s*=\s*"([^"]*)"'
    foreach ($line in Get-Content -LiteralPath $Path -Encoding UTF8) {
        if ($line -match $pattern) { return $Matches[1] }
    }
    return ''
}

function Write-Utf8Bom {
    # README 用带 BOM 的 UTF-8：Windows 记事本与旧版 PowerShell 都能正确识别中文。
    param([string]$Path, [string]$Text)
    [System.IO.File]::WriteAllText($Path, $Text, (New-Object System.Text.UTF8Encoding($true)))
}

# ---------- 版本一致性 ----------

$Version = Get-TomlValue -Path (Join-Path $Root 'viva.toml') -Key 'version'
if ([string]::IsNullOrWhiteSpace($Version)) {
    throw '读不到 viva.toml 的 [app] version'
}

$MainGo = Join-Path $Root 'cmd\devbox\main.go'
$SrcVersion = ''
foreach ($line in Get-Content -LiteralPath $MainGo -Encoding UTF8) {
    if ($line -match '^var version = "([^"]*)"') {
        $SrcVersion = $Matches[1]
        break
    }
}
if ($Version -ne $SrcVersion) {
    throw "版本不一致：viva.toml=$Version，cmd\devbox\main.go=$SrcVersion。先统一版本再打包。"
}

# ---------- 构建发行版与安装包 ----------

if (-not $SkipBuild) {
    Write-Host '== 构建发行版与安装包 ==' -ForegroundColor Cyan
    # build.ps1 自己会做版本校验、图标检查与产物 -version 自检。
    & (Join-Path $PSScriptRoot 'build.ps1') release -Arch $Arch -Verify:$Verify
    if ($LASTEXITCODE -ne 0) {
        throw "构建失败（退出码 $LASTEXITCODE）"
    }
}

$Setup = Join-Path $Root "build\release\DevBox-$Version-windows-$Arch-setup.exe"
if (-not (Test-Path -LiteralPath $Setup)) {
    throw @"
找不到安装包：$Setup
升级包需要 NSIS 安装包。请先准备 makensis（任选一种）：
  1) winget install NSIS.NSIS（需要管理员）
  2) 把 NSIS 3.x 的 zip 解压到 %LOCALAPPDATA%\DevBoxTools\nsis
  3) 设置环境变量 MAKENSIS 指向 makensis.exe
然后重新运行本脚本（或先跑 build.cmd release）。
"@
}

# -SkipBuild 会直接复用已有安装包：同样做一次完整性检查，避免把截断的包打进升级包。
$SetupBytes = (Get-Item -LiteralPath $Setup).Length
$ExePath = Join-Path $Root 'build\release\devbox.exe'
if (Test-Path -LiteralPath $ExePath) {
    $ExeBytes = (Get-Item -LiteralPath $ExePath).Length
    if (($SetupBytes * 100) -lt ($ExeBytes * 25)) {
        throw "安装包不完整：$Setup 只有 $SetupBytes 字节（程序 $ExeBytes 字节）。可能上次打包被中断，请重新运行 build-upgrade.cmd。"
    }
}
$SevenZip = Get-Command 7z -ErrorAction SilentlyContinue
if ($SevenZip) {
    $verifyLog = & $SevenZip.Source t $Setup 2>&1
    if ($LASTEXITCODE -ne 0) {
        Write-Host ($verifyLog | Out-String) -ForegroundColor Red
        throw "安装包完整性测试失败（7z t）：$Setup"
    }
}

# ---------- 组装升级包 ----------

$StageName = "DevBox-$Version-upgrade"
$Stage = Join-Path $Root "build\upgrade\$StageName"
if (Test-Path -LiteralPath $Stage) {
    Remove-Item -LiteralPath $Stage -Recurse -Force
}
New-Item -ItemType Directory -Force -Path $Stage | Out-Null

$SetupName = Split-Path -Leaf $Setup
Copy-Item -LiteralPath $Setup -Destination (Join-Path $Stage $SetupName) -Force

$Readme = @"
DevBox $Version 升级包
====================

适用对象
  已经安装过 DevBox 的 Windows 用户。安装程序会跟随原安装位置原地升级，
  不需要先卸载旧版；配置、便签、剪贴板历史与聊天记录都保留在 %APPDATA%\DevBox。

升级步骤
  1. 不用先手动退出 DevBox。安装程序会先结束正在运行的实例（右下角托盘里的常驻进程也一起），
     落完新文件后，结束页默认勾选的「安装完成后启动 DevBox」会把它重新拉起来 —— 装完即新版本。
  2. 双击 upgrade.cmd，或直接双击 $SetupName。
  3. 安装程序会自动识别旧版本与原安装目录，按提示完成升级。
  4. 若第 1 步的复选框被取消，或没看到窗口，从开始菜单或桌面快捷方式启动 DevBox 即可。

静默升级（部署/脚本）
  $SetupName /S
  指定目录：$SetupName /S /D=D:\Program Files\DevBox
  注意：/D= 必须放在最后，路径不要加引号。
  /S 会结束正在运行的 DevBox，但不会自动启动（无人值守环境可能没有桌面会话）。

回滚
  重新运行旧版本的安装包即可覆盖回来；用户数据不会因升级或卸载被删除。

校验
  SHA256SUMS.txt 记录了本包内所有文件的 SHA-256，可用
  certutil -hashfile <文件名> SHA256
  或 PowerShell 的 Get-FileHash 核对。
"@

Write-Utf8Bom -Path (Join-Path $Stage 'README.txt') -Text ($Readme.TrimStart() + "`r`n")

# .cmd 保持纯 ASCII：cmd.exe 按 OEM 代码页解析，中文在 UTF-8 下可能被当成命令。
$Launcher = @'
@echo off
setlocal
cd /d "%~dp0"

set "SETUP="
for %%F in ("DevBox-*-setup.exe") do set "SETUP=%%~fF"
if not defined SETUP (
    echo [ERROR] DevBox setup executable not found in this folder.
    pause
    exit /b 1
)

echo Starting DevBox upgrade...
echo The running DevBox will be closed automatically and restarted when done.
start "" "%SETUP%"
exit /b 0
'@
[System.IO.File]::WriteAllText(
    (Join-Path $Stage 'upgrade.cmd'),
    ($Launcher.TrimStart() -replace "`r?`n", "`r`n"),
    [System.Text.Encoding]::ASCII
)

$HashLines = foreach ($file in (Get-ChildItem -LiteralPath $Stage -File | Sort-Object Name)) {
    $hash = (Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash
    "$hash  $($file.Name)"
}
[System.IO.File]::WriteAllText(
    (Join-Path $Stage 'SHA256SUMS.txt'),
    (($HashLines -join "`r`n") + "`r`n"),
    [System.Text.Encoding]::ASCII
)

$Zip = Join-Path $Root "build\release\DevBox-$Version-upgrade.zip"
if (Test-Path -LiteralPath $Zip) {
    Remove-Item -LiteralPath $Zip -Force
}
Compress-Archive -Path (Join-Path $Stage '*') -DestinationPath $Zip -CompressionLevel Optimal

$ZipSize = '{0:N1} MB' -f ((Get-Item -LiteralPath $Zip).Length / 1MB)
$ZipHash = (Get-FileHash -LiteralPath $Zip -Algorithm SHA256).Hash

Write-Host ''
Write-Host '升级包完成：' -ForegroundColor Green
Write-Host "  $Zip  ($ZipSize)"
Write-Host "  SHA256 $ZipHash"
Write-Host ''
Write-Host '包含：'
Get-ChildItem -LiteralPath $Stage -File | ForEach-Object {
    Write-Host ("  {0,-32} {1,10:N1} KB" -f $_.Name, ($_.Length / 1KB))
}

}
finally {
    Pop-Location
}
