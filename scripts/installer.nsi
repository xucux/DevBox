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
!include "WinVer.nsh"
!include "x64.nsh"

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
; 机器级安装的安装程序是提权进程，结束页直接拉起 DevBox 会让它继承管理员权限
; （托盘常驻程序不该以管理员身份跑），所以只提供「创建桌面快捷方式」，不自动启动。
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
LangString CREATE_DESKTOP_SHORTCUT ${LANG_ENGLISH} "Create a desktop shortcut"
LangString CREATE_DESKTOP_SHORTCUT ${LANG_SIMPCHINESE} "创建桌面快捷方式"
LangString NEEDS_WINDOWS ${LANG_ENGLISH} "${APP_NAME} needs Windows 10 or Windows Server 2016 or later."
LangString NEEDS_WINDOWS ${LANG_SIMPCHINESE} "${APP_NAME} 需要 Windows 10 或 Windows Server 2016 或更高版本。"
LangString NEEDS_ARCH ${LANG_ENGLISH} "${APP_NAME} needs 64-bit Windows."
LangString NEEDS_ARCH ${LANG_SIMPCHINESE} "${APP_NAME} 需要 64 位 Windows。"
LangString KEEP_DATA ${LANG_ENGLISH} "Your settings and chat history stay in %APPDATA%\DevBox and are not removed."
LangString KEEP_DATA ${LANG_SIMPCHINESE} "配置、便签与聊天记录保留在 %APPDATA%\DevBox，卸载不会删除。"

; DevBox 关窗只隐藏到托盘，安装/升级时进程大概率还活着。Windows 不允许删除或覆盖
; 正在运行的镜像，但允许改名：把旧文件挪开，新文件就能落位，旧进程继续跑旧镜像。
; 连改名都失败才提示用户退出（/S 静默安装时按取消处理，避免卡死在无人值守场景）。
!macro EnsureClosed un
Function ${un}EnsureClosed
  retry:
  ${IfNot} ${FileExists} "$INSTDIR\${APP_EXE}"
    Return
  ${EndIf}
  ClearErrors
  Delete "$INSTDIR\${APP_EXE}"
  ${IfNot} ${Errors}
    Return
  ${EndIf}
  Push $1
  System::Call 'kernel32::GetTickCount()i .r1'
  ClearErrors
  Rename "$INSTDIR\${APP_EXE}" "$INSTDIR\${APP_EXE}.$1.old"
  ${IfNot} ${Errors}
    Pop $1
    Return
  ${EndIf}
  Pop $1
  MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(CLOSE_APP)" /SD IDCANCEL IDRETRY retry
  Abort
FunctionEnd
!macroend
!insertmacro EnsureClosed ""
!insertmacro EnsureClosed "un."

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
  ${IfNot} ${RunningX64}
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
