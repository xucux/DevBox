DevBox portable (Windows)
=========================

No installation is needed: run devbox.exe.

Where your data lives
  %APPDATA%\DevBox  -- config, notes, clipboard history, chat database, backups.
  Deleting or moving this folder does NOT delete your data; the portable
  copy and the installed copy share the same %APPDATA%\DevBox.

Upgrading
  1. Quit DevBox from the tray icon (right-click -> exit).
  2. Replace devbox.exe with the new one from the release page.
  Your settings carry over.

Notes
  - A portable copy does not create Start menu or desktop shortcuts and does
    not register an uninstaller. Use the setup.exe release if you want those.
  - If Windows SmartScreen warns about the file, choose "More info" then
    "Run anyway". The binaries are not code-signed yet.
  - Tray icon, autostart and single-instance behaviour are the same as the
    installed copy; only one copy may run at a time.
