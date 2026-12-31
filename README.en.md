<div align="center">
  <img src="assets/app-icon.png" width="96" alt="DevBox icon" />
  <h1>DevBox</h1>
  <p><strong>Every small dev tool you reach for daily, in one native desktop box</strong></p>
  <p>Notes · Sticky notes · Clipboard · LAN chat · Processes &amp; ports · Environment · Git &amp; SSH · Capture proxy · AI assistant · Translate · Toolbox</p>
  <p>
    <a href="https://github.com/xucux/DevBox/releases"><img src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux-0078D4?logo=windows&logoColor=white" alt="Platform" /></a>
    <img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go" />
    <a href="https://vivaui.dev"><img src="https://img.shields.io/badge/UI-Viva%200.6-6C5CE7" alt="Viva" /></a>
    <img src="https://img.shields.io/badge/version-0.1.4-2563EB" alt="Version" />
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-3DA639" alt="License" /></a>
  </p>
  <p><a href="README.md">简体中文</a> · <strong>English</strong></p>
</div>

<p align="center">
  <img src="docs/screenshots/home.png" width="860" alt="DevBox main window: sidebar navigation plus content area" />
</p>

---

## What it is

DevBox is a developer toolbox for Windows and Linux desktops: a single process, a native GPU-rendered UI, and no WebView. It lives in the system tray, and `Ctrl+Alt+N` pops up a floating sticky-note panel whenever you need it.

The motivation is simple — the things you use every day are scattered across a dozen browser tabs, scripts and folders:

- **Stop opening browser tabs** for Base64, JSON, JWT, regex or base conversion. Everything is computed locally, so sensitive text never leaves the machine.
- **Stop wondering what you copied five minutes ago.** Clipboard history classifies entries by type, previews images, and can hand an entry straight to a toolbox tool for further processing.
- **Stop clicking through system dialogs** to fix `PATH` or switch a JDK. Environment variables, Hosts, and Git/SSH config all have a GUI with snapshots and diffs.
- **Chat and send files to machines on the same LAN** without standing up a server first.

All data stays local: no accounts, no cloud sync. WebDAV backup is opt-in and only packages a fixed allowlist.

---

## Features

### Daily

| Feature | What it does |
|---|---|
| **Notes** | Organize Markdown files in folders, search titles and content, edit and preview side by side, and copy code blocks with one click. |
| **Sticky notes** | Desktop notes with pin and "convert to note"; paired with a **mini panel** (per-pixel transparent window) whose opacity is adjustable, position is draggable and remembered |
| **Clipboard** | History auto-classified as text / link / path / JSON / image / file; double-click to preview (with image zoom); "Send to…" hands content to a toolbox tool; honors the OS "do not record" flag and can skip suspected secrets |
| **LAN chat** | Auto-discovers peers on the same subnet: direct and group chats, file and image transfer, emoji and sticker packs, offline message delivery; a built-in mobile H5 page joins via QR code; plus a Dou Dizhu easter egg |

### System

| Feature | What it does |
|---|---|
| **Processes** | List (CPU / memory / start time / path), search, kill; **file-lock lookup** — find out which process holds a given exe or directory |
| **Ports & routes** | Every listening port with its owning process, listen-only filter, search by port/address/process; IPv4 route table view and edits (writes go through elevation) |
| **Environment** | JDK discovery and default-version switching, npm cache and global prefix, pnpm global bin, user-level `PATH` editing with ordering, Hosts editor; every write takes a snapshot first and restores only after a diff preview |
| **Scheduled shutdown** | Presets or a custom countdown, cancellable at any time |

### Development

| Feature | What it does |
|---|---|
| **Git & SSH** | Grouped `gitconfig` editing (identity / behavior / network), SSH key generation and ssh-agent management, key comments rendered as badges, read-only private key viewer; `ssh config` edited block by block, order preserved, only the edited block is rewritten, with GitHub / GitLab / Gitee / Bitbucket templates |
| **Capture proxy** | Local HTTP/HTTPS capture proxy (default port `8888`): start/stop listening, newest-first request list (method / status / duration), host aggregation with type / status / search filters, General / Request / Response / Cookies details (JSON indentation, gzip decoding); **HTTPS man-in-the-middle decryption** (self-signed root CA, per-host leaf certificate cache, upstream certificate summary, passthrough host rules, WebSocket upgrades recorded as handshake + byte counts); the toolbar "System proxy" switch takes over and restores the system proxy manually (off by default, restored on stop/exit, one-click restore after an abnormal exit); the "Connect device" dialog installs/removes the root certificate on this machine, exports it, enables LAN listening and shows a setup QR code (`/` setup page, `/devbox-ca.crt` download); HAR export, `Ctrl/⌘+F` search, `Delete` to remove the selected entry, host context menu (copy host / filter by host), optional strict upstream certificate verification |
| **Cheatsheet (in Toolbox)** | Moved from the sidebar into a Toolbox card: Linux / Windows / Docker / Git commands stored as JSON and updatable with the app; search, favorites, copy-only (never executes) |
| **AI assistant** | OpenAI-compatible providers (SSE or plain HTTP), chat, quick translate with an editable prompt, provider config import/export |
| **Translate** | Alibaba Cloud / Tencent Cloud / DeepL engines with credentials in the system keychain; text translation with source/target languages, automatic chunking for long texts, history refill; `Ctrl+Alt+T` opens a mini panel where Enter translates and Enter again copies and closes; the naming page turns a Chinese description into camelCase / PascalCase / snake_case candidates with Java keyword and `java.lang` collision checks |
| **Toolbox** | Search 29 tools and entries (including the cheatsheet) for encoding, JSON, regex, encryption, SSL certificates, key generation, images, ADB and more. **Symmetric encryption** covers SM4, DES, Triple DES, AES, RC2, RC4, RC5, RC6, Blowfish, Rabbit, XOR, Morse code and Caesar cipher (ECB / CBC / CFB / OFB / CTR / GCM, PKCS#7 / zero / no padding, Base64 / Hex). **Asymmetric encryption** covers RSA (PKCS#1 v1.5 / OAEP-SHA256) and SM2 (PKCS#8 / PKIX keys, C1C3C2 / C1C2C3 ciphertexts, SM3 signing / verification with a configurable user ID). **PQC encryption** does post-quantum hybrid encryption with ML-KEM (FIPS 203) over HPKE (HKDF-SHA256 / AES-256-GCM), covering ML-KEM-768+X25519 (X-Wing, default), ML-KEM-768, ML-KEM-1024+P384 and ML-KEM-1024 key generation / encryption / decryption (Base64 / Hex, optional context info). **SSL certificates** cover checking a site's certificate (TLS handshake readout of expiry, hostname match and system trust chain), parsing PEM certificates into their details, converting Pfx/P12 to PEM (certificate chain / private key / public key) and generating self-signed certificates (RSA / ECDSA, PKCS12 or PEM storage, with `.pfx` saving). Everything is computed locally. Use `Ctrl+F` (`⌘F` on macOS) to search names, descriptions and groups. Press Enter to open a single match. cURL requests, remote port checks and SSL certificate checks use the network. |

### Extras

- **Recommended software**: a Markdown-backed app list that can refresh from a remote URL.
- **Backup**: WebDAV upload / restore with a fixed allowlist and a new / overwrite / skip preview before restoring.
- **Desktop integration**: system tray, single-instance lock, launch at login (off by default), global `Ctrl+Alt+N` for the mini panel.
- **Interface** supports English and Chinese. Use the button next to DevBox in the title bar to collapse or expand navigation. Preview five palettes in Settings → Appearance and choose Light, Dark or System.

---

## Screenshots

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/notes.png" width="440" alt="Notes · Markdown preview"><br><sub><b>Notes · Markdown preview</b></sub></td>
    <td width="50%"><img src="docs/screenshots/clipboard.png" width="440" alt="Clipboard · type detection and preview"><br><sub><b>Clipboard · type detection and preview</b></sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/lanchat.png" width="440" alt="LAN chat · conversations, replies, files"><br><sub><b>LAN chat · conversations, replies, files</b></sub></td>
    <td width="50%"><img src="docs/screenshots/process.png" width="440" alt="Processes · list and file locks"><br><sub><b>Processes · list and file locks</b></sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/net.png" width="440" alt="Ports and routes"><br><sub><b>Ports and routes</b></sub></td>
    <td width="50%"><img src="docs/screenshots/env.png" width="440" alt="Environment · JDK switching"><br><sub><b>Environment · JDK switching</b></sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/git-ssh.png" width="440" alt="Git & SSH"><br><sub><b>Git & SSH</b></sub></td>
    <td width="50%"><img src="docs/screenshots/tools.png" width="440" alt="Toolbox · 22 tools"><br><sub><b>Toolbox · 22 tools</b></sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/manual.png" width="440" alt="Command cheatsheet"><br><sub><b>Command cheatsheet</b></sub></td>
    <td width="50%"><img src="docs/screenshots/backup.png" width="440" alt="WebDAV backup"><br><sub><b>WebDAV backup</b></sub></td>
  </tr>
</table>

<p align="center">
  <img src="docs/screenshots/panel.png" width="190" alt="Mini sticky panel" />
  <img src="docs/screenshots/settings-light.png" width="320" alt="Light theme" />
  <img src="docs/screenshots/settings-dark.png" width="320" alt="Dark theme" />
  <br />
  <sub>Mini sticky panel (adjustable opacity, remembers its position) · light/dark × five palettes, with explicit three-layer surfaces (canvas / page / card)</sub>
</p>

---

## Tech stack

| Area | Choice |
|---|---|
| Language | Go 1.26+ (`GOTOOLCHAIN=auto`, no manual install needed) |
| UI | [Viva](https://github.com/vivaui/viva) v0.6.12, native GPU rendering, no WebView |
| Storage | [bbolt](https://github.com/etcd-io/bbolt) (pure Go, no CGO) + plain JSON config + Markdown files |
| Networking | `net/http` + `gorilla/websocket` (LAN chat and the mobile H5 page) |
| Platform | `golang.org/x/sys` (Win32 / Linux syscalls) behind the `internal/platform` interfaces |
| Build | `viva build` produces the Windows GUI release plus an NSIS installer |

The trade-off: Viva's Windows backend is still marked Experimental. In exchange, windowing, input, virtualized tables and Markdown rendering come from the framework — one binary, no runtime dependencies.

---

## Getting started

### Install a release

1. Grab the latest release from [Releases](https://github.com/xucux/DevBox/releases): Windows gets `DevBox-<version>-windows-amd64-setup.exe` (or `-arm64-`) and a portable zip; Linux gets `.deb` / `.rpm` / `.tar.gz` for amd64 and arm64; macOS gets `.dmg` / `.zip` for Apple Silicon and Intel.
2. The installer defaults to `D:\Program Files\DevBox`, falling back to the system `Program Files` when no fixed `D:` drive exists.
3. Uninstalling keeps `%APPDATA%\DevBox` (config, notes, chat history).

> The portable build is just `devbox.exe` — no installation required.

### Build from source

Requirements: Go 1.26+ and the `viva` CLI (the repo pins its version via the `tool` directive in `go.mod`).

```bash
# optional environment check
go tool viva doctor

# compile and test
go build ./...
go test ./...

# hot-reload development
go tool viva dev ./cmd/devbox

# produce dev + release builds (release also tries to build the NSIS installer)
./scripts/build.sh              # bash
.\build.cmd release -Verify     # PowerShell on Windows (runs checks first)
```

Artifacts: `build/dev/devbox.exe` (console build, logs visible), `build/release/devbox.exe` (GUI subsystem, embedded icon), and `build/release/DevBox-<version>-windows-<arch>-setup.exe`.

---

## Project layout

```
DevBox/
├── cmd/devbox/            # wiring and startup only
├── internal/
│   ├── app/               # window, tray, single instance, global shortcut, lifecycle
│   ├── shell/             # main frame: sidebar + content area + settings modal
│   ├── kit/               # theme tokens, i18n, list/table adapters, toast
│   ├── core/              # config, bbolt store, logging, paths, handoff
│   ├── platform/          # platform interfaces + windows/ + linux/ implementations
│   └── feature/           # one subpackage per feature, no cross-imports
├── assets/                # go:embed: i18n, cheatsheet JSON, icons, emoji, mobile H5
├── docs/                  # build/release docs, Viva guide, screenshots
├── plan/                  # iteration plans (with index)
└── fixdoc/                # incident notes (symptom / repro / root cause / fix / verification)
```

Rules of the house: features never import each other — cross-feature actions go through `internal/core/handoff` (the clipboard's "Send to…" menu is generated from a registry); business code never calls syscalls directly.

---

## Data and privacy

Data root: `%APPDATA%\DevBox` on Windows, `~/.config/devbox` on Linux.

| Path | Contents |
|---|---|
| `config.json` | Main config (theme, language, clipboard preferences, backup settings) |
| `notes/*.md` | Note bodies, plain Markdown, openable in any editor |
| `data.db` | Clipboard history (bbolt) |
| `lanchat/lanchat.db` | Chat messages and group data |
| `lanchat/config.json` | Chat config (nickname, discovery port, H5 port) |
| `cache/clipboard/` | Clipboard image cache, safe to delete |
| `backups/` | Snapshots of config, environment variables, Git and SSH files |
| `logs/` | Runtime logs |

Deliberate decisions:

- Clipboard history is **not encrypted at rest**, but WebDAV backup **excludes** it by default (opt in explicitly, with a second confirmation).
- Chat history and chat config are never included in backups.
- Content flagged "do not record" by the OS is never stored — there is no switch to override it.
- LAN chat traffic is plaintext in v1 and only broadcast on the local network; the UI says so.
- Sensitive text tools (Base64 / JSON / JWT and friends) compute locally and make no network calls.

---

## Known limitations

- **Windows-first**: Viva's Windows backend is officially Experimental, so acceptance is done on Windows. Linux builds compile and pass unit tests, but UI polish may lag.
- No macOS artifacts yet.
- Environment and route edits only manage **user-level** settings; operations needing admin rights prompt for elevation and degrade to read-only with an explanation.
- LAN chat is plaintext, so it is not suited to untrusted networks.

## Roadmap

- Auto-update: the publish-side contract (`latest.json` + detached Ed25519 signature) is specified; client-side check and install are pending.
- Linux UI parity and on-device verification.
- Remote maintenance flow for the cheatsheet and recommended-software lists.

---

## Contributing

Three hard rules (see [AGENTS.md](AGENTS.md)):

1. Medium or large iterations start with a plan in `plan/yyyy-MM-dd-name.md` covering current state, goals, data model, design, acceptance and risks.
2. Every bug fix gets a write-up in `fixdoc/yyyy-MM-dd-title.md` plus an index entry.
3. Docs ship in the same commit as the code they describe.

Before submitting, please pass:

```bash
go build ./... && go test ./... && go tool viva vet ./... && go vet -tags visual ./...
```

A feature package exposes only `New(deps) *Feature` plus the fixed `ID / Title / View` methods — new features should follow that shape under `internal/feature/<name>`.

---

## License

[MIT](LICENSE) © 2026 好好学习，天天向上

If this little box saves you a few browser tabs and directory hunts, a star is appreciated ⭐
