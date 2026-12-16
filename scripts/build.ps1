# DevBox 打包脚本（PowerShell 5.1+ / PowerShell 7）
#
# 与 scripts/build.sh 功能对齐，Windows 上直接用 PowerShell 跑，不需要 Git Bash。
#
#   .\scripts\build.ps1                  两种都出（dev + release）
#   .\scripts\build.ps1 dev              只出开发版（保留控制台与符号，版本带 -dev.<sha>）
#   .\scripts\build.ps1 release          只出发行版（GUI 子系统、去符号、图标与版本资源）
#   .\scripts\build.ps1 -Verify          先跑编译/测试/vet 再打包
#   .\scripts\build.ps1 -Clean           先清掉 build\dev 与 build\release
#
# 版本规则（与 build.sh 一致）：
#   发行版 = viva.toml 的 [app] version；cmd\devbox\main.go 的 var version 必须与之一致，
#            不一致脚本直接报错（发行版的图标/版本资源取自 viva.toml，关于页取自 main.go）。
#   开发版 = <版本>-dev.<git sha>[.dirty]，通过 -ldflags -X 注入。
#
# 产物：
#   build\dev\devbox.exe        开发版
#   build\release\devbox.exe    发行版
#   build\release\DevBox-<版本>-windows-<arch>-setup.exe   Windows 发行版的安装包（需要 makensis；arm64 需 3.10+）
#
# 安装包默认装到 D:\Program Files\DevBox（D-28；D: 不是固定盘时退回系统 Program Files）。
# makensis 的查找顺序：$env:MAKENSIS → PATH → %LOCALAPPDATA%\DevBoxTools\nsis\makensis.exe；
# 都找不到就跳过安装包并给出提示（不出安装包不算构建失败）。

[CmdletBinding()]
param(
    [Parameter(Position = 0)]
    [ValidateSet('dev', 'release', 'all')]
    [string]$Mode = 'all',

    [ValidateSet('windows', 'linux')]
    [string]$Target = 'windows',

    [ValidateSet('amd64', 'arm64')]
    [string]$Arch = 'amd64',

    # 编译前跑 go build / go test / go vet / viva vet
    [switch]$Verify,

    # 先清掉 build\dev 与 build\release
    [switch]$Clean,

    # 有 makensis 也不打安装包
    [switch]$NoInstaller
)

$ErrorActionPreference = 'Stop'

# Go 工具（icogen、viva）输出的是 UTF-8；中文 Windows 的控制台默认 GBK，
# 不显式指定就会把「→」「字节」这类字符显示成乱码。
try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch { }

# 工作目录固定到仓库根（脚本在 scripts\ 下）。
$Root = Split-Path -Parent $PSScriptRoot
Push-Location $Root
try {

# ---------- 小工具 ----------

function Invoke-Exe {
    # 跑外部命令并检查退出码。PowerShell 默认不会因为 exe 返回非 0 而报错，
    # 不显式检查就会出现「编译失败但脚本继续」。
    param(
        [Parameter(Mandatory)][string]$FilePath,
        [string[]]$Arguments = @()
    )
    & $FilePath @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$FilePath 执行失败（退出码 $LASTEXITCODE）"
    }
}

function Get-FileSize {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path)) { return '-' }
    $bytes = (Get-Item -LiteralPath $Path).Length
    if ($bytes -ge 1GB) { return '{0:N1} GB' -f ($bytes / 1GB) }
    if ($bytes -ge 1MB) { return '{0:N1} MB' -f ($bytes / 1MB) }
    if ($bytes -ge 1KB) { return '{0:N1} KB' -f ($bytes / 1KB) }
    return "$bytes B"
}

function Get-ExeVersion {
    # 跑 <exe> -version 并返回它打印的版本行。
    #
    # 不能用 `& $exe -version` 直接接管道：发行版是 GUI 子系统的程序，
    # PowerShell 不会把它的 stdout 接到管道里，拿到的永远是空串。
    #
    # 也不用 Start-Process：它会把进程环境复制进一个字典，环境里存在
    # HTTPS_PROXY / https_proxy 这种只差大小写的同名变量时（IDE、代理工具常这么干），
    # 字典直接抛 ArgumentException「已添加项」。ProcessStartInfo 走的是继承环境，不碰那个字典。
    param([Parameter(Mandatory)][string]$Path)

    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $Path
    $psi.Arguments = '-version'
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.CreateNoWindow = $true

    $proc = [System.Diagnostics.Process]::Start($psi)
    try {
        $out = $proc.StandardOutput.ReadToEnd()
        $proc.WaitForExit()
        if ($proc.ExitCode -ne 0) {
            throw "$Path -version 退出码 $($proc.ExitCode)"
        }
        return $out.Trim()
    } finally {
        $proc.Dispose()
    }
}

function Get-TomlValue {
    # 从 viva.toml 里取 [app] 段下的某个键。只处理本文件用到的简单 key = "value"。
    #
    # 必须显式 -Encoding UTF8：PowerShell 5.1 默认按系统代码页（中文 Windows 是 GBK）
    # 读无 BOM 的 UTF-8 文件，会把中文注释解码错、甚至吞掉行尾的换行，
    # 导致后面的行被合并、正则匹配不到。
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

# ---------- 版本一致性 ----------

$TomlVersion = Get-TomlValue -Path (Join-Path $Root 'viva.toml') -Key 'version'
if ([string]::IsNullOrWhiteSpace($TomlVersion)) {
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
if ($TomlVersion -ne $SrcVersion) {
    throw "版本不一致：viva.toml=$TomlVersion，cmd\devbox\main.go=$SrcVersion。`n" +
          '先把两处改成同一个版本再构建（发行版的版本资源取自 viva.toml，关于页取自 main.go）。'
}

# git sha：不在 git 仓库或没装 git 时用 nogit，不阻断打包。
$Sha = 'nogit'
try {
    $shaOut = & git rev-parse --short HEAD 2>$null
    if ($LASTEXITCODE -eq 0 -and $shaOut) { $Sha = $shaOut.Trim() }
} catch {
    $Sha = 'nogit'
}

# 脏工作区标记：有未提交改动时版本带 .dirty，避免把「本地改过的包」当成干净构建。
$Dirty = ''
try {
    & git diff --quiet --ignore-submodules 2>$null
    $hasUnstaged = ($LASTEXITCODE -ne 0)
    & git diff --cached --quiet --ignore-submodules 2>$null
    $hasStaged = ($LASTEXITCODE -ne 0)
    if ($hasUnstaged -or $hasStaged) { $Dirty = '.dirty' }
} catch {
    $Dirty = ''
}

$DevVersion = "$TomlVersion-dev.$Sha$Dirty"

# 只有「目标平台与架构都等于宿主」时产物才能在本机跑 -version 自检；
# 在 x64 宿主上交叉编 arm64 时不能尝试执行。
$HostOS = (& go env GOHOSTOS).Trim()
$HostArch = (& go env GOHOSTARCH).Trim()

$ExeSuffix = if ($Target -eq 'windows') { '.exe' } else { '' }
$DevOut = Join-Path $Root "build\dev\devbox$ExeSuffix"
$RelOut = Join-Path $Root "build\release\devbox$ExeSuffix"

# ---------- 编译前检查 ----------

if ($Clean) {
    foreach ($dir in @('build\dev', 'build\release')) {
        $full = Join-Path $Root $dir
        if (Test-Path -LiteralPath $full) {
            Remove-Item -LiteralPath $full -Recurse -Force
        }
    }
    Write-Host '已清理 build\dev、build\release'
}

if ($Verify) {
    Write-Host '== 编译前检查 ==' -ForegroundColor Cyan
    Invoke-Exe go @('build', './...')

    # -linkmode=external：Go 1.27 的内置链接器在 Windows 上构建
    # 「viva + golang.org/x/sys/windows」的 PIE 测试二进制时会产出 init 即退出的产物
    # （fixdoc/2026-12-06-平台包测试二进制异常退出.md）。外部链接可绕过，不影响优化。
    Invoke-Exe go @('test', '-ldflags=-linkmode=external', './...')
    Invoke-Exe go @('vet', '-tags', 'visual', './...')
    Invoke-Exe go @('tool', 'viva', 'vet', './...')
    Write-Host '检查通过' -ForegroundColor Green
}

# ---------- 开发版 ----------

function Build-Dev {
    $dir = Split-Path -Parent $DevOut
    New-Item -ItemType Directory -Force -Path $dir | Out-Null

    Write-Host '== 开发版 ==' -ForegroundColor Cyan
    Write-Host "版本 $DevVersion（控制台保留、符号保留）"

    # CGO_ENABLED=0：禁 CGO，产物是纯静态单文件（与 build.sh 一致）。
    $env:CGO_ENABLED = '0'
    $env:GOOS = $Target
    $env:GOARCH = $Arch
    try {
        Invoke-Exe go @(
            'build', '-trimpath',
            '-ldflags', "-X main.version=$DevVersion",
            '-o', $DevOut, './cmd/devbox'
        )
    } finally {
        Remove-Item Env:\CGO_ENABLED -ErrorAction SilentlyContinue
        Remove-Item Env:\GOOS -ErrorAction SilentlyContinue
        Remove-Item Env:\GOARCH -ErrorAction SilentlyContinue
    }

    Write-Host "-> $DevOut  ($(Get-FileSize $DevOut))" -ForegroundColor Green

    # 本机同平台同架构的产物才跑 -version 自检：跨平台/跨架构构建的执行不了。
    if ($Target -eq $HostOS -and $Arch -eq $HostArch) {
        $got = Get-ExeVersion -Path $DevOut
        if ($got -ne "devbox $DevVersion") {
            throw "版本校验失败：程序自报 '$got'，期望 'devbox $DevVersion'"
        }
    }
}

# ---------- 发行版 ----------

function Build-Release {
    $dir = Split-Path -Parent $RelOut
    New-Item -ItemType Directory -Force -Path $dir | Out-Null

    Write-Host '== 发行版 ==' -ForegroundColor Cyan
    Write-Host "版本 $TomlVersion（GUI 子系统、去符号、图标与版本资源来自 viva.toml）"

    if ($Target -eq 'windows') {
        $iconRel = Get-TomlValue -Path (Join-Path $Root 'viva.toml') -Key 'icon'
        if ([string]::IsNullOrWhiteSpace($iconRel)) {
            throw 'viva.toml 没配 [app] icon，发行版会退回系统默认图标；先补上再构建。'
        }
        $iconFull = Join-Path $Root $iconRel
        if (-not (Test-Path -LiteralPath $iconFull)) {
            throw "图标文件不存在：$iconRel（可用 go run tools/brandgen/main.go 重新生成）"
        }
    }

    # viva build 负责 trimpath、去符号、Windows GUI 子系统、图标与版本资源。
    # 输出先收进变量再打印：既能在失败时原样回放，也省掉临时文件。
    $log = & go tool viva build -target $Target -arch $Arch -o $RelOut ./cmd/devbox 2>&1
    $code = $LASTEXITCODE
    $text = ($log | Out-String)
    if ($code -ne 0) {
        Write-Host $text -ForegroundColor Red
        throw 'viva build 失败'
    }
    Write-Host $text.TrimEnd()

    if ($text -match 'no icon') {
        throw "viva 报告图标没打进去（检查图标是否为正方形 PNG >= 128px）"
    }

    Write-Host "-> $RelOut  ($(Get-FileSize $RelOut))" -ForegroundColor Green

    if ($Target -eq $HostOS -and $Arch -eq $HostArch) {
        $got = Get-ExeVersion -Path $RelOut
        if ($got -ne "devbox $TomlVersion") {
            throw "版本校验失败：程序自报 '$got'，期望 'devbox $TomlVersion'"
        }
    }
}

# ---------- 安装包 ----------

function Find-Makensis {
    # NSIS 是本机可选依赖：环境变量 > PATH > 便携版目录（官方 zip 解压即用，免管理员）。
    if ($env:MAKENSIS -and (Test-Path -LiteralPath $env:MAKENSIS)) { return $env:MAKENSIS }
    $cmd = Get-Command makensis -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    $portable = Join-Path $env:LOCALAPPDATA 'DevBoxTools\nsis\makensis.exe'
    if (Test-Path -LiteralPath $portable) { return $portable }
    return ''
}

function Build-Installer {
    if ($NoInstaller) {
        Write-Host '== 安装包 ==' -ForegroundColor Cyan
        Write-Host '已跳过（-NoInstaller）'
        return ''
    }
    if ($Target -ne 'windows') { return '' }

    $makensis = Find-Makensis
    if ([string]::IsNullOrWhiteSpace($makensis)) {
        Write-Host '== 安装包 ==' -ForegroundColor Cyan
        Write-Host '没找到 makensis，跳过安装包。安装方式（任选一种）：'
        Write-Host '  1) winget install NSIS.NSIS（需要管理员）'
        Write-Host '  2) 把 NSIS 3.x 的 zip 解压到 %LOCALAPPDATA%\DevBoxTools\nsis'
        Write-Host '  3) 设置环境变量 MAKENSIS 指向 makensis.exe'
        return ''
    }

    # ARM64 安装包需要 NSIS 3.10+（安装器里的 IsWow64Process2 架构校验与 ARM64 支持）。
    if ($Arch -eq 'arm64') {
        $verText = (& $makensis -VERSION 2>$null | Out-String).Trim()
        $verMatch = [regex]::Match($verText, 'v?(\d+)\.(\d+)')
        $arm64Ok = $false
        if ($verMatch.Success) {
            $verMajor = [int]$verMatch.Groups[1].Value
            $verMinor = [int]$verMatch.Groups[2].Value
            $arm64Ok = ($verMajor -gt 3) -or ($verMajor -eq 3 -and $verMinor -ge 10)
        }
        if (-not $arm64Ok) {
            Write-Host '== 安装包 ==' -ForegroundColor Cyan
            Write-Host "makensis 版本 $verText 不支持 ARM64 安装包（需要 3.10+），已跳过"
            return ''
        }
    }

    Write-Host '== 安装包 ==' -ForegroundColor Cyan

    # 4 段数字版本号：NSIS 的 VIProductVersion 只接受 a.b.c.d。
    # 预发布版本（0.2.0-beta.1）的数字部分取 0.2.0：后缀只出现在文件名与显示文案里。
    $numericBase = ($TomlVersion -split '-')[0]
    $parts = @($numericBase.Split('.'))
    while ($parts.Count -lt 4) { $parts += '0' }
    $versionNumeric = ($parts[0..3] -join '.')

    $iconRel = Get-TomlValue -Path (Join-Path $Root 'viva.toml') -Key 'icon'
    # Out-Host：函数要返回安装包路径，icogen 的进度行不能混进返回值。
    Invoke-Exe go @('run', 'tools/icogen/main.go', $iconRel, 'build\release\app.ico') | Out-Host

    $installer = Join-Path $Root "build\release\DevBox-$TomlVersion-windows-$Arch-setup.exe"
    $installerName = Split-Path -Leaf $installer

    # 注意：makensis 的路径必须给**反斜杠的 Windows 相对路径**（相对 scripts\）。
    # 写 `../build/...` 或绝对路径都会得到 "no files found"（NSIS 只按反斜杠归一化）。
    $log = & $makensis -V2 `
        "-DAPP_VERSION=$TomlVersion" `
        "-DAPP_VERSION_NUMERIC=$versionNumeric" `
        '-DSRC_EXE=..\build\release\devbox.exe' `
        '-DSRC_ICON=..\build\release\app.ico' `
        "-DOUT_FILE=..\build\release\$installerName" `
        'scripts\installer.nsi' 2>&1
    $code = $LASTEXITCODE
    $text = ($log | Out-String)
    if ($code -ne 0) {
        Write-Host $text -ForegroundColor Red
        throw 'makensis 失败'
    }
    Write-Host $text.TrimEnd()

    if (-not (Test-Path -LiteralPath $installer)) {
        throw "makensis 报告成功但没产出 $installer"
    }

    # 完整性自检：makensis 被中断、或两次构建同时写同一个 OUT_FILE 时，会留下
    # 「文件存在但被截断」的安装包；这种包直到用户双击才报
    # "Installer integrity check has failed"。按体积比例与 7z 测试兜底。
    $setupBytes = (Get-Item -LiteralPath $installer).Length
    $exeBytes = (Get-Item -LiteralPath $RelOut).Length
    if ($setupBytes -lt 1MB -or ($setupBytes * 100) -lt ($exeBytes * 25)) {
        throw ("安装包不完整：$installer 只有 $setupBytes 字节（程序 $exeBytes 字节）。`n" +
            '常见原因是 makensis 被中断，或同时跑了多个打包进程；请重新执行 build.cmd release。')
    }
    $sevenZip = Get-Command 7z -ErrorAction SilentlyContinue
    if ($sevenZip) {
        $verifyLog = & $sevenZip.Source t $installer 2>&1
        if ($LASTEXITCODE -ne 0) {
            Write-Host ($verifyLog | Out-String) -ForegroundColor Red
            throw "安装包完整性测试失败（7z t）：$installer"
        }
    }

    Write-Host "-> $installer  ($(Get-FileSize $installer))" -ForegroundColor Green
    Write-Host '   默认安装位置：D:\Program Files\DevBox（D: 不是固定盘时退回系统 Program Files）'
    return $installer
}

# ---------- 主流程 ----------

$BuiltDev = $false
$BuiltRel = $false
$InstallerOut = ''

switch ($Mode) {
    'dev' { Build-Dev; $BuiltDev = $true }
    'release' { Build-Release; $BuiltRel = $true }
    'all' { Build-Dev; Build-Release; $BuiltDev = $true; $BuiltRel = $true }
}

if ($BuiltRel) { $InstallerOut = Build-Installer }

Write-Host ''
Write-Host '完成。产物：' -ForegroundColor Cyan
if ($BuiltDev) { Write-Host "  开发版  $DevOut  $(Get-FileSize $DevOut)" }
if ($BuiltRel) { Write-Host "  发行版  $RelOut  $(Get-FileSize $RelOut)" }
if ($InstallerOut) { Write-Host "  安装包  $InstallerOut  $(Get-FileSize $InstallerOut)" }

}
finally {
    Pop-Location
}
