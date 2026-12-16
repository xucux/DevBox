@echo off
rem Build the Windows upgrade package (release + NSIS installer + versioned zip).
rem
rem   build-upgrade.cmd               build release/installer, then package the zip
rem   build-upgrade.cmd -Verify       run build/test/vet before packaging
rem   build-upgrade.cmd -SkipBuild    reuse the installer already in build\release
rem   build-upgrade.cmd -Arch arm64   package the arm64 installer (default: host arch)
rem
rem All logic lives in scripts\build-upgrade.ps1. This wrapper only forwards the
rem call with the right execution policy so nobody has to type -ExecutionPolicy.

setlocal EnableDelayedExpansion
cd /d "%~dp0"

powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\build-upgrade.ps1" %*
set EXITCODE=%ERRORLEVEL%

if not "%EXITCODE%"=="0" (
    echo.
    echo Upgrade package build failed with exit code %EXITCODE%
)

rem Pause only when double-clicked, so the window does not vanish.
rem Explorer runs: %COMSPEC% /c ""C:\...\build-upgrade.cmd" " -- note the doubled
rem quote after /c. A terminal invocation never produces two adjacent quotes.
rem Delayed expansion keeps quote characters from breaking the IF parse when
rem the caller passes arguments (for example -SkipBuild).
set "CMDLINE=!CMDCMDLINE!"
if not "!CMDLINE!"=="!CMDLINE:""=!" pause

exit /b %EXITCODE%
