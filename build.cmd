@echo off
rem DevBox build entry point for CMD (double-click or run in a terminal).
rem
rem   build.cmd                  build both (dev + release)
rem   build.cmd release          build release only
rem   build.cmd dev              build dev only
rem   build.cmd all -Verify      run build/test/vet first, then package
rem   build.cmd all -Clean       remove build\dev and build\release first
rem
rem All logic lives in scripts\build.ps1. This wrapper only forwards the call
rem with the right execution policy so nobody has to type -ExecutionPolicy.
rem
rem NOTE: keep this file ASCII-only. cmd.exe reads .cmd with the OEM code page
rem (GBK on Chinese Windows), so a UTF-8 comment can be parsed as a command.

setlocal
cd /d "%~dp0"

powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\build.ps1" %*
set EXITCODE=%ERRORLEVEL%

if not "%EXITCODE%"=="0" (
    echo.
    echo Build failed with exit code %EXITCODE%
)

rem Pause only when double-clicked, so the window does not vanish.
rem Explorer runs: %COMSPEC% /c ""C:\...\build.cmd" " -- note the doubled
rem quote after /c. A terminal invocation never produces two adjacent quotes.
set "CMDLINE=%CMDCMDLINE%"
if not "%CMDLINE%"=="%CMDLINE:""=%" pause

exit /b %EXITCODE%
