# DevBox 版本号修改脚本（交互式）
#
# 唯一版本来源是 viva.toml 的 [app] version；cmd\devbox\main.go 的 var version
# 必须与之一致（构建脚本会校验）。本脚本同时改这两处，并做写入校验。
#
# 用法：
#   .\version.cmd                  # 交互：patch / minor / major / 手动输入
#   .\version.cmd 0.2.1            # 直接指定版本
#   .\version.cmd -Bump minor      # 按语义化版本递增
#   .\version.cmd -Set 0.2.1 -Yes  # 非交互（脚本/CI）
#
# 只收三段数字：viva.toml 写 0.2.1-beta.1 会让 `viva build` 失败。测试版的做法是
# 先把版本升到下一个 patch（0.2.2），再打带后缀的 tag（v0.2.2-beta.1），CI 会识别成
# beta 通道并标成预发布。

[CmdletBinding()]
param(
    # 直接指定目标版本（x.y.z，三段数字）
    [Parameter(Position = 0)]
    [string]$Set,

    # 按语义化版本递增
    [ValidateSet('patch', 'minor', 'major')]
    [string]$Bump,

    # 跳过确认（仍会校验版本格式）
    [switch]$Yes
)

$ErrorActionPreference = 'Stop'

# 中文提示按 UTF-8 输出，避免中文 Windows 控制台把提示显示成乱码。
try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch { }

# 工作目录固定到仓库根（脚本在 scripts\ 下）。
$Root = Split-Path -Parent $PSScriptRoot
Push-Location $Root
try {

$TomlPath = Join-Path $Root 'viva.toml'
$MainPath = Join-Path $Root 'cmd\devbox\main.go'

function Read-Text {
    param([string]$Path)
    return [System.IO.File]::ReadAllText($Path, [System.Text.Encoding]::UTF8)
}

function Write-Text {
    # 两个文件原本都是无 BOM 的 UTF-8，这里保持一致。
    param([string]$Path, [string]$Text)
    [System.IO.File]::WriteAllText($Path, $Text, (New-Object System.Text.UTF8Encoding($false)))
}

function Get-TomlVersion {
    param([string]$Text)
    $m = [regex]::Match($Text, '(?m)^\s*version\s*=\s*"([^"]*)"')
    if (-not $m.Success) { throw 'viva.toml 里找不到 version = "..."' }
    return $m.Groups[1].Value
}

function Get-MainVersion {
    param([string]$Text)
    $m = [regex]::Match($Text, '(?m)^var version = "([^"]*)"')
    if (-not $m.Success) { throw 'cmd\devbox\main.go 里找不到 var version = "..."' }
    return $m.Groups[1].Value
}

function Set-TomlVersion {
    param([string]$Text, [string]$Version)
    $pattern = '(?m)^(\s*version\s*=\s*")[^"]*(")'
    return [regex]::Replace($Text, $pattern, { param($m) $m.Groups[1].Value + $Version + $m.Groups[2].Value })
}

function Set-MainVersion {
    param([string]$Text, [string]$Version)
    $pattern = '(?m)^(var version = ")[^"]*(")'
    return [regex]::Replace($Text, $pattern, { param($m) $m.Groups[1].Value + $Version + $m.Groups[2].Value })
}

# Parse-Semver 解析 x.y.z（允许前缀 v）；不是三段数字时返回 $null。
#
# 只收三段数字是 Viva 的硬限制：viva.toml 的 [app] version 若写 0.2.1-beta.1，
# `viva build` 会直接拒绝（must be one to three dot-separated numbers），Windows 安装包的
# VIProductVersion 也只收数字。所以清单里永远只写 0.2.1，测试版标记放在 git tag 上
# （v0.2.1-beta.1），由 CI 识别成 beta 通道。每次测试版也要占用一个新的 patch 号。
function Parse-Semver {
    param([string]$Raw)
    $m = [regex]::Match($Raw.Trim(), '^[vV]?(\d+)\.(\d+)\.(\d+)$')
    if (-not $m.Success) { return $null }
    return @{
        Major = [int]$m.Groups[1].Value
        Minor = [int]$m.Groups[2].Value
        Patch = [int]$m.Groups[3].Value
    }
}

function Format-Semver {
    param($Parsed)
    return "$($Parsed.Major).$($Parsed.Minor).$($Parsed.Patch)"
}

function Get-BumpedVersion {
    param([string]$Current, [string]$Kind)
    $parsed = Parse-Semver $Current
    if ($null -eq $parsed) { throw "当前版本 $Current 不是 x.y.z，无法自动递增" }
    switch ($Kind) {
        'major' { return "$($parsed.Major + 1).0.0" }
        'minor' { return "$($parsed.Major).$($parsed.Minor + 1).0" }
        default { return "$($parsed.Major).$($parsed.Minor).$($parsed.Patch + 1)" }
    }
}

# ---------- 读取并校验两处版本 ----------

$tomlText = Read-Text $TomlPath
$mainText = Read-Text $MainPath
$tomlVersion = Get-TomlVersion $tomlText
$mainVersion = Get-MainVersion $mainText

Write-Host '当前版本' -ForegroundColor Cyan
Write-Host "  viva.toml        : $tomlVersion"
Write-Host "  cmd\\devbox\\main.go : $mainVersion"

if ($tomlVersion -ne $mainVersion) {
    Write-Host '两处版本不一致。' -ForegroundColor Yellow
    $unify = $true
    if (-not $Yes) {
        $answer = Read-Host "以 viva.toml 的 $tomlVersion 为准统一吗？[Y/n]"
        if ($answer -match '^(n|no|否)$') { $unify = $false }
    }
    if (-not $unify) { throw '版本不一致，已取消' }
    Write-Text $TomlPath (Set-TomlVersion $tomlText $tomlVersion)
    Write-Text $MainPath (Set-MainVersion $mainText $tomlVersion)
    $mainText = Set-MainVersion $mainText $tomlVersion
    $mainVersion = $tomlVersion
    Write-Host "已统一为 $tomlVersion" -ForegroundColor Green
}

$current = $tomlVersion
$currentParsed = Parse-Semver $current
$target = ''

if ($Set -and $Bump) { throw '不能同时使用 -Set 和 -Bump' }

if ($Set) {
    $parsed = Parse-Semver $Set
    if ($null -eq $parsed) { throw "版本号必须是三段数字 x.y.z（测试版用下一个 patch 号，后缀放在 git tag 上）：$Set" }
    $target = Format-Semver $parsed
} elseif ($Bump) {
    $target = Get-BumpedVersion $current $Bump
} else {
    # 交互菜单
    while ($true) {
        Write-Host ''
        Write-Host "当前版本：$current" -ForegroundColor Cyan
        if ($null -ne $currentParsed) {
            Write-Host "  1) patch  -> $(Get-BumpedVersion $current 'patch')"
            Write-Host "  2) minor  -> $(Get-BumpedVersion $current 'minor')"
            Write-Host "  3) major  -> $(Get-BumpedVersion $current 'major')"
            Write-Host '  4) 手动输入'
        } else {
            Write-Host '  当前版本不是 x.y.z，只能手动输入。'
            Write-Host '  1) 手动输入'
        }
        Write-Host '  0) 退出'

        $choice = (Read-Host '选择').Trim()
        if ($choice -eq '0') { Write-Host '已取消' -ForegroundColor Yellow; return }

        if ($null -ne $currentParsed) {
            if ($choice -eq '1') { $target = Get-BumpedVersion $current 'patch'; break }
            if ($choice -eq '2') { $target = Get-BumpedVersion $current 'minor'; break }
            if ($choice -eq '3') { $target = Get-BumpedVersion $current 'major'; break }
            if ($choice -eq '4') {
                $raw = (Read-Host '输入新版本（x.y.z）').Trim()
                $manual = Parse-Semver $raw
                if ($null -eq $manual) { Write-Host '格式不对，请重试' -ForegroundColor Yellow; continue }
                $target = Format-Semver $manual
                break
            }
        } elseif ($choice -eq '1') {
            $raw = (Read-Host '输入新版本（x.y.z）').Trim()
            $manual = Parse-Semver $raw
            if ($null -eq $manual) { Write-Host '格式不对，请重试' -ForegroundColor Yellow; continue }
            $target = Format-Semver $manual
            break
        }

        Write-Host '无效选择，请重新输入。' -ForegroundColor Yellow
    }
}

if ($target -eq $current) {
    Write-Host "版本已经是 $current，无需修改。" -ForegroundColor Green
    return
}

if (-not $Yes) {
    $answer = Read-Host "确认把版本从 $current 改为 $target 并写入两个文件？[Y/n]"
    if ($answer -match '^(n|no|否)$') { Write-Host '已取消' -ForegroundColor Yellow; return }
}

# ---------- 写入并校验 ----------

$tomlText = Set-TomlVersion $tomlText $target
$mainText = Set-MainVersion $mainText $target
Write-Text $TomlPath $tomlText
Write-Text $MainPath $mainText

$newToml = Get-TomlVersion (Read-Text $TomlPath)
$newMain = Get-MainVersion (Read-Text $MainPath)
if ($newToml -ne $target -or $newMain -ne $target) {
    throw "写入校验失败：viva.toml=$newToml，main.go=$newMain，期望 $target"
}

Write-Host ''
Write-Host "版本已更新：$current -> $target" -ForegroundColor Green
Write-Host '  viva.toml'
Write-Host '  cmd\devbox\main.go'
Write-Host ''
Write-Host '下一步：' -ForegroundColor Cyan
Write-Host '  .\build.cmd release -Verify'

}
catch {
    Write-Host "错误：$($_.Exception.Message)" -ForegroundColor Red
    exit 1
}
finally {
    Pop-Location
}
