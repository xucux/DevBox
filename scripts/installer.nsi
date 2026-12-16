; DevBox 的 NSIS 安装包脚本（NSIS 3.x，Unicode）。
;
; 由 scripts/build.sh / scripts/build.ps1 在发行版构建之后调用 makensis 编译，
; 参数用 -D 传进来（脚本里有默认值，单独跑 makensis 也能出一个占位包）：
;
;   makensis -DAPP_VERSION=0.1.1 -DAPP_VERSION_NUMERIC=0.1.1.0 \
;            -DSRC_EXE=..\build\release\devbox.exe -DSRC_ICON=..\build\release\app.ico \
;            -DOUT_FILE=..\build\release\DevBox-0.1.1-setup.exe scripts/installer.nsi
;
; 路径一律写**反斜杠的 Windows 相对路径**（相对本文件所在的 scripts\）：
; makensis 只认反斜杠，写成 `../build/...` 会得到「no files found」。
;
; 装完即换新版：安装前 taskkill 结束托盘里的旧进程，落完新文件后由结束页默认勾选的
; 「安装完成后启动 DevBox」把它重新拉起来（经 explorer.exe 中转，避免继承管理员令牌）。
;
; 安装位置（D-28）：默认 D:\Program Files\DevBox；D: 不是固定盘时退回系统
; $PROGRAMFILES64\DevBox；已安装过则跟随注册表里记录的原位置；用户在
; 「选择安装位置」页或命令行 /D= 指定时以用户为准。

Unicode true
SetCompressor /SOLID lzma
ManifestDPIAware true
; GetVersionEx 会被 8.1+ 伪装成 6.2，manifest 不写全版本会让 ${AtLeastWin10} 失效。
ManifestSupportedOS Win7 Win8 Win8.1 Win10

!ifndef APP_NAME
  !define APP_NAME "DevBox"
!endif
!ifndef APP_VERSION
  !define APP_VERSION "0.0.0"
!endif
!ifndef APP_VERSION_NUMERIC
  !define APP_VERSION_NUMERIC "0.0.0.0"
!endif
!ifndef APP_ID
  !define APP_ID "dev.xucux.devbox"
!endif
!ifndef APP_PUBLISHER
  !define APP_PUBLISHER "DevBox"
!endif
!ifndef APP_COPYRIGHT
  !define APP_COPYRIGHT "Copyright (c) 2025-2026 DevBox"
!endif
!ifndef APP_EXE
  !define APP_EXE "devbox.exe"
!endif
!ifndef SRC_EXE
  !error "SRC_EXE 未定义：先跑 scripts/build.sh release 生成发行版 exe"
!endif
!ifndef OUT_FILE
  !define OUT_FILE "DevBox-setup.exe"
!endif

; 安装包图标（可选）：没有就退回 NSIS 默认图标。
!ifdef SRC_ICON
  !if /FileExists "${SRC_ICON}"
    !define HAVE_ICON
  !endif
!endif

!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_ID}"
!define FALLBACK_DIR "$PROGRAMFILES64\${APP_NAME}"

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "StrFunc.nsh"
!include "WinVer.nsh"
!include "x64.nsh"

; 启动兜底里查一次进程输出，用子串查找判断进程在不在（StrFunc 会同时生成 un. 版本，
; 这里只用安装器的那个；StrStrAdv 的最后一参 0 = 不区分大小写，tasklist 的镜像名大小写不定）。
${Using:StrFunc} StrStrAdv

Name "${APP_NAME}"
OutFile "${OUT_FILE}"
BrandingText "${APP_NAME} ${APP_VERSION}"
RequestExecutionLevel admin
InstallDir "${FALLBACK_DIR}"

!define MUI_ABORTWARNING
!ifdef HAVE_ICON
  !define MUI_ICON "${SRC_ICON}"
  !define MUI_UNICON "${SRC_ICON}"
!endif
; 结束页两个复选框：
;   1) 「安装完成后启动 DevBox」默认勾选 —— 旧进程已经被结束过，装完就直接是新版本在跑；
;      启动走 RestartApp（explorer 中转去提权），不能交给 MUI 默认的 Exec。
;   2) 「创建桌面快捷方式」走 MUI 的「显示说明」槽位。
; 静默安装（/S）根本不显示结束页，所以两个都不会发生：无人值守部署可能连桌面会话都没有，
; 那种机器上自动拉起一个托盘程序只会变成看不见的僵尸进程。
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "$(RESTART_APP)"
!define MUI_FINISHPAGE_RUN_FUNCTION RestartApp
!define MUI_FINISHPAGE_SHOWREADME
!define MUI_FINISHPAGE_SHOWREADME_TEXT "$(CREATE_DESKTOP_SHORTCUT)"
!define MUI_FINISHPAGE_SHOWREADME_FUNCTION CreateDesktopShortcut
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "SimpChinese"

LangString CLOSE_APP ${LANG_ENGLISH} "Close ${APP_NAME} and try again."
LangString CLOSE_APP ${LANG_SIMPCHINESE} "请先退出 ${APP_NAME}（包括右下角托盘里的常驻进程），然后重试。"
LangString CLOSED_OLD_APP ${LANG_ENGLISH} "${APP_NAME} was closed. The new version starts when the installation finishes."
LangString CLOSED_OLD_APP ${LANG_SIMPCHINESE} "已结束正在运行的 ${APP_NAME}，安装完成后会启动新版本。"
LangString CLOSED_OLD_APP_UNINST ${LANG_ENGLISH} "${APP_NAME} was closed so its files can be removed."
LangString CLOSED_OLD_APP_UNINST ${LANG_SIMPCHINESE} "已结束正在运行的 ${APP_NAME}，以便删除程序文件。"
LangString RESTART_APP ${LANG_ENGLISH} "Launch ${APP_NAME} after installation"
LangString RESTART_APP ${LANG_SIMPCHINESE} "安装完成后启动 ${APP_NAME}"
LangString CREATE_DESKTOP_SHORTCUT ${LANG_ENGLISH} "Create a desktop shortcut"
LangString CREATE_DESKTOP_SHORTCUT ${LANG_SIMPCHINESE} "创建桌面快捷方式"
LangString NEEDS_WINDOWS ${LANG_ENGLISH} "${APP_NAME} needs Windows 10 or Windows Server 2016 or later."
LangString NEEDS_WINDOWS ${LANG_SIMPCHINESE} "${APP_NAME} 需要 Windows 10 或 Windows Server 2016 或更高版本。"
LangString NEEDS_ARCH ${LANG_ENGLISH} "${APP_NAME} needs 64-bit Windows (x64 or ARM64)."
LangString NEEDS_ARCH ${LANG_SIMPCHINESE} "${APP_NAME} 需要 64 位 Windows（x64 或 ARM64）。"
LangString KEEP_DATA ${LANG_ENGLISH} "Your settings and chat history stay in %APPDATA%\DevBox and are not removed."
LangString KEEP_DATA ${LANG_SIMPCHINESE} "配置、便签与聊天记录保留在 %APPDATA%\DevBox，卸载不会删除。"

; DevBox 关窗只隐藏到托盘，安装/升级时进程大概率还活着。旧做法是「改名挪开」——新文件能
; 落位，但旧进程继续跑旧版本，装完仍要用户自己从托盘退出再重开。现在要求「装完就换新版」，
; 所以先结束旧进程，再落新文件，最后把它拉起来。
;
; taskkill 的退出码就是「刚才是否在跑」的答案：0 = 至少结束了一个进程，128 = 没找到，
; 其它（1/2/5）是权限/参数问题 —— 不用细究，后面的 EnsureClosed 会兜底。
!macro StopRunningApp un msg
Function ${un}StopRunningApp
  ClearErrors
  nsExec::ExecToStack 'taskkill /F /T /IM ${APP_EXE}'
  Pop $R0 ; 退出码（"0"/"128"/"error"/"timeout"）
  Pop $R1 ; 命令输出，不关心
  ${If} $R0 == "0"
    DetailPrint "${msg}"
  ${EndIf}
FunctionEnd
!macroend
!insertmacro StopRunningApp "" "$(CLOSED_OLD_APP)"
!insertmacro StopRunningApp "un." "$(CLOSED_OLD_APP_UNINST)"

; 落文件的四步兜底：删除 → 自愈重试 → 改名挪开 → 提示退出。
; Windows 不允许删除或覆盖正在运行的镜像，但允许改名；改名留着给「结束进程失败
; （权限/杀软占用）」的场景，连改名都失败才打扰用户（/S 静默安装按取消处理，
; 避免卡死在无人值守的机器上）。
!macro EnsureClosed un
Function ${un}EnsureClosed
  StrCpy $R2 0
  retry:
  ${IfNot} ${FileExists} "$INSTDIR\${APP_EXE}"
    Return
  ${EndIf}
  ClearErrors
  Delete "$INSTDIR\${APP_EXE}"
  ${IfNot} ${Errors}
    Return
  ${EndIf}
  ; 进程刚被结束，镜像句柄往往还差几十毫秒才释放：先自己重试两秒，别急着弹窗逼用户点。
  IntOp $R2 $R2 + 1
  ${If} $R2 < 10
    Sleep 200
    Goto retry
  ${EndIf}
  Push $R1
  System::Call 'kernel32::GetTickCount()i .r1'
  ClearErrors
  Rename "$INSTDIR\${APP_EXE}" "$INSTDIR\${APP_EXE}.$R1.old"
  ${IfNot} ${Errors}
    Pop $R1
    Return
  ${EndIf}
  Pop $R1
  MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(CLOSE_APP)" /SD IDCANCEL IDRETRY retry
  Abort
FunctionEnd
!macroend
!insertmacro EnsureClosed ""
!insertmacro EnsureClosed "un."

; 查 devbox.exe 在不在跑，结果写 $R4（"1" = 在跑）。
; tasklist 按镜像名过滤，语言无关；StrStrAdv 找不到会 SetErrors，比解析输出格式可靠。
Function AppRunning
  StrCpy $R4 "0"
  nsExec::ExecToStack 'tasklist /FI "IMAGENAME eq ${APP_EXE}" /NH'
  Pop $R0
  Pop $R1
  ; 参数：结果|正向|结果取右侧|不回显|循环 0 次|不区分大小写（镜像名大小写不定）。
  ClearErrors
  ${StrStrAdv} $R3 $R1 "${APP_EXE}" ">" ">" "0" "0" "0"
  ${IfNot} ${Errors}
    StrCpy $R4 "1"
  ${EndIf}
FunctionEnd

; 结束页「安装完成后启动」复选框的实现。不能直接 Exec：提权安装程序拉起的子进程会继承
; 管理员令牌，托盘常驻程序不该以管理员身份跑。先让 explorer.exe 中转 —— 由桌面 shell
; 用当前登录用户的令牌代跑（NSIS 里不引插件做「去提权启动」的常规办法）。
; 中转是「请求」不是「创建」，失败也不报错，所以事后自己要盯着进程起没起来。
Function RestartApp
  ${IfNot} ${FileExists} "$INSTDIR\${APP_EXE}"
    Return
  ${EndIf}

  ; 已经有一份在跑（结束进程失败，或用户自己先开了）就不再拉：单实例会收敛，
  ; 但没必要制造一次「窗口被唤醒又消失」的闪烁。
  Call AppRunning
  ${If} $R4 == "1"
    Return
  ${EndIf}

  ClearErrors
  Exec '"$WINDIR\explorer.exe" "$INSTDIR\${APP_EXE}"'

  ; 最多等 4 秒（explorer 转发 + 进程创建都在几百毫秒内，等这么久只是给慢机器留余量）。
  StrCpy $R2 0
  wait:
  Sleep 400
  Call AppRunning
  ${If} $R4 == "1"
    Return
  ${EndIf}
  IntOp $R2 $R2 + 1
  ${If} $R2 < 10
    Goto wait
  ${EndIf}

  ; 中转没成（没有桌面 shell 等）：退回直启。会继承管理员令牌，但总比
  ; 「用户以为装完就能用、结果什么都没有」好。
  Exec '"$INSTDIR\${APP_EXE}"'
FunctionEnd

; 结束页的复选框走 MUI 的「显示说明」槽位：静默安装（/S）不会创建桌面快捷方式。
; 只有真的建成功才写标记，卸载时按标记删，避免误删用户自己放的同名快捷方式。
Function CreateDesktopShortcut
  CreateShortcut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}"
  ${IfNot} ${Errors}
    WriteRegDWORD HKLM "${UNINSTALL_KEY}" "DesktopShortcut" 1
  ${EndIf}
FunctionEnd

Function .onInit
  ${IfNot} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "$(NEEDS_WINDOWS)" /SD IDOK
    Abort
  ${EndIf}
  ; 架构校验：接受 x64（0x8664=34404）与 ARM64（0xAA64=43620）。
  ; 32 位安装器在 64 位 Windows 上用 IsWow64Process2 取原生机器码（与 viva 生成的
  ; NSIS 模板同一写法）；取不到（太老的系统）或不是这两种架构都拒绝。
  System::Call 'kernel32::GetCurrentProcess()p.r1'
  System::Call 'kernel32::IsWow64Process2(p r1, *i .r2, *i .r3)i .r0'
  ${If} $0 == 0
    MessageBox MB_OK|MB_ICONSTOP "$(NEEDS_ARCH)" /SD IDOK
    Abort
  ${EndIf}
  ${If} $3 != 34404
  ${AndIf} $3 != 43620
    MessageBox MB_OK|MB_ICONSTOP "$(NEEDS_ARCH)" /SD IDOK
    Abort
  ${EndIf}
  SetRegView 64
  SetShellVarContext all

  ; 升级/重装跟随已安装的位置；只有首次安装才挑默认位置。
  ${If} $INSTDIR == "${FALLBACK_DIR}"
    ReadRegStr $0 HKLM "${UNINSTALL_KEY}" "InstallLocation"
    ${If} $0 != ""
      StrCpy $INSTDIR $0
    ${Else}
      ; 需求：默认装 D 盘 Program Files。D: 必须是固定盘（3）——
      ; 光驱/可移动盘/网络盘上装出来的程序拔盘就没了，那还不如退回系统盘。
      System::Call 'kernel32::GetDriveType(t "D:\")i .r0'
      ${If} $0 == 3
        StrCpy $INSTDIR "D:\Program Files\${APP_NAME}"
      ${EndIf}
    ${EndIf}
  ${EndIf}
FunctionEnd

Function un.onInit
  SetRegView 64
  SetShellVarContext all
FunctionEnd

VIProductVersion "${APP_VERSION_NUMERIC}"
VIFileVersion "${APP_VERSION_NUMERIC}"
VIAddVersionKey /LANG=${LANG_ENGLISH} "ProductName" "${APP_NAME}"
VIAddVersionKey /LANG=${LANG_ENGLISH} "CompanyName" "${APP_PUBLISHER}"
VIAddVersionKey /LANG=${LANG_ENGLISH} "LegalCopyright" "${APP_COPYRIGHT}"
VIAddVersionKey /LANG=${LANG_ENGLISH} "FileDescription" "${APP_NAME} Setup"
VIAddVersionKey /LANG=${LANG_ENGLISH} "FileVersion" "${APP_VERSION}"
VIAddVersionKey /LANG=${LANG_ENGLISH} "ProductVersion" "${APP_VERSION}"
VIAddVersionKey /LANG=${LANG_SIMPCHINESE} "ProductName" "${APP_NAME}"
VIAddVersionKey /LANG=${LANG_SIMPCHINESE} "CompanyName" "${APP_PUBLISHER}"
VIAddVersionKey /LANG=${LANG_SIMPCHINESE} "LegalCopyright" "${APP_COPYRIGHT}"
VIAddVersionKey /LANG=${LANG_SIMPCHINESE} "FileDescription" "${APP_NAME} 安装程序"
VIAddVersionKey /LANG=${LANG_SIMPCHINESE} "FileVersion" "${APP_VERSION}"
VIAddVersionKey /LANG=${LANG_SIMPCHINESE} "ProductVersion" "${APP_VERSION}"

Section "${APP_NAME}" SecMain
  SectionIn RO

  ; 先结束托盘里的旧进程（不结束，新的永远「装了但没跑」），再处理镜像文件。
  Call StopRunningApp
  Call EnsureClosed
  ; 上一次升级挪开的旧镜像，这次没进程占着就清掉。
  ClearErrors
  Delete "$INSTDIR\${APP_EXE}.*.old"

  SetOutPath "$INSTDIR"
  ; 文件修改时间会写进安装包，同一版本两次打包就会不一样，关掉它。
  SetDateSave off
  File "/oname=${APP_EXE}" "${SRC_EXE}"

  CreateShortcut "$SMPROGRAMS\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}"
  WriteUninstaller "$INSTDIR\Uninstall.exe"

  WriteRegStr HKLM "${UNINSTALL_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "Publisher" "${APP_PUBLISHER}"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "DisplayIcon" '"$INSTDIR\${APP_EXE}",0'
  WriteRegStr HKLM "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKLM "${UNINSTALL_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKLM "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNINSTALL_KEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  ; 卸载也先结束进程：镜像活着时 Delete 只会静默失败，卸载完留一个点不掉的残骸。
  Call un.StopRunningApp
  Call un.EnsureClosed

  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\${APP_EXE}.*.old"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"

  Delete "$SMPROGRAMS\${APP_NAME}.lnk"
  ; 只在安装程序当年建过快捷方式时删（标记见 CreateDesktopShortcut）。
  ReadRegDWORD $0 HKLM "${UNINSTALL_KEY}" "DesktopShortcut"
  ${If} $0 == 1
    Delete "$DESKTOP\${APP_NAME}.lnk"
  ${EndIf}

  ; 用户数据（%APPDATA%\DevBox：配置、便签、剪贴板库、聊天库/身份）刻意不删：
  ; 卸载后再装回来能接着用，误删不可逆。
  DetailPrint "$(KEEP_DATA)"

  DeleteRegKey HKLM "${UNINSTALL_KEY}"
SectionEnd
