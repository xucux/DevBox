@echo off
rem DevBox version bump entry point for CMD (double-click or run in a terminal).
rem
rem   version.cmd                   interactive: patch / minor / major / custom
rem   version.cmd 0.2.0             set an exact version
rem   version.cmd -Bump minor       semantic bump
rem   version.cmd -Set 0.2.0 -Yes  non-interactive
rem
rem All logic lives in scripts\version.ps1. This wrapper only forwards the call
rem with the right execution policy so nobody has to type -ExecutionPolicy.
rem
rem NOTE: keep this file ASCII-only. cmd.exe reads .cmd with the OEM code page
rem (GBK on Chinese Windows), so a UTF-8 comment can be parsed as a command.

setlocal EnableDelayedExpansion
cd /d "%~dp0"

powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\version.ps1" %*
set EXITCODE=%ERRORLEVEL%

if not "%EXITCODE%"=="0" (
    echo.
    echo Version update failed with exit code %EXITCODE%
)

rem Pause only when double-clicked, so the window does not vanish.
rem Explorer runs: %COMSPEC% /c ""C:\...\version.cmd" " -- note the doubled
rem quote after /c. A terminal invocation never produces two adjacent quotes.
set "CMDLINE=!CMDCMDLINE!"
if not "!CMDLINE!"=="!CMDLINE:""=!" pause

exit /b %EXITCODE%
