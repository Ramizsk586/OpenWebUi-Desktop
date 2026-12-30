# OpenWebUi Desktop

A lightweight, frameless Go desktop wrapper for [Open WebUI](https://github.com/open-webui/open-webui) on Windows, featuring an embedded Microsoft Edge WebView2 view, local AI launchers, ngrok public sharing, and a built-in OpenAI-compatible multi-account API router.

## Features

### Desktop Shell & Open WebUI
- **Custom Frameless Window:** Warm charcoal-olive dark title bar (`34px`) with Minimize, Maximize/Restore, and Close controls, edge/corner resizing, Windows 11 rounded corners, and a live status indicator (`gray` = stopped, `yellow` = starting, `green` = running).
- **Embedded WebView2 (HiDPI):** Per-Monitor DPI Awareness v2, persistent session storage (`dist/webview_data/`), live URL pill, and external links restricted to `http://` / `https://` opened in your default browser.
- **Cross-Device Conda Detection:** Automatically scans `PATH`, `~/.conda/environments.txt`, Conda `envs/`, common install paths, and available drives (`C:`–`Z:`). Includes guided **Install Open WebUI** setup (Python 3.11 via `conda-forge`) and low-RAM environment toggles.
- **Color-Syntaxed Console & System Tray:** Embedded `RICHEDIT50W` log viewer (`INFO`, `OK`, `WARN`, `ERROR`), optional minimize-to-tray, single-instance guard, and persistent window/zoom state.

### Local Models (`Ctrl+N` → Local Models)
- Detects and manages **LM Studio** (`lms.exe`), **Ollama**, and **llama.cpp** (`llama-server.exe`).
- Browse GGUF models with parameter badges, sizes, context/GPU settings, live logs, and optional `winget` installation for `llama.cpp`.
- Stops only the child processes launched by OpenWebUi (never force-kills unrelated external LM Studio, Ollama, or `llama-server` instances).

### Ngrok Public Link (`Ctrl+N` → Ngrok)
- Detects `ngrok.exe` (or installs via `winget` / updates in place), saves your authtoken via explicit input (never reads your clipboard automatically, redacts echoed tokens in logs), and exposes your local Open WebUI port over HTTPS with one-click copy/open.

### Built-in API Router (`Ctrl+N` → Server)
- **No-API-Key Local Endpoint:** Binds strictly to loopback `http://127.0.0.1:20128/v1` (adjustable via the port stepper in the Server tab). Connect inside Open WebUI under **Settings → Connections → OpenAI** by pasting the Endpoint URL and leaving the API Key empty.
- **Google (Gemini API):** Supports both API keys and Google OAuth 2.0 + PKCE (automatically routes OAuth Bearer tokens to the native Gemini REST API).
- **ChatGPT (OpenAI):**
  - **Codex OAuth (default):** Connects ChatGPT Free, Plus, Pro, and Team accounts using `http://localhost:1455/auth/callback` (PKCE + `prompt=login` for multi-account isolation), workspace binding from `id_token`, `chatgpt.com/backend-api/codex/models` live catalog (zero quota spent probing), `chatgpt.com/backend-api/codex/responses` streaming/JSON translation with **tool calling** and **prompt caching** (`prompt_cache_key` + `session_id`), and 5h / 7d quota tracking from `wham/usage` and response headers.
  - **Sign in with ChatGPT (SIWC):** Also available via the **Use SIWC** button with dynamic agent registration, JWKS ID-token verification, `earliest_refresh_at` handling, and structured error mapping.
- **Smart Rotation & Caching:** Supports Sticky and Round-Robin account rotation, automatic cooldowns on `429` / `401` / `403` / `5xx` and exhausted quotas, per-account serialized token refresh, and **once-per-app-session auto-probing** (stop/start reuses cached responding models; click **Probe Models** to refresh on demand).
- **Security Hardening:**
  - Secrets (API keys, OAuth access/refresh/ID tokens, client secrets) are encrypted at rest with **Windows DPAPI** (`dpapi:v1:` prefix) inside `0600` atomic JSON writes (`dist/config/router.json`).
  - Loopback-only CORS origin check (`127.0.0.1`, `localhost`, `[::1]`) blocks cross-origin requests from external browser sites (`403 Forbidden`) while allowing server-side Open WebUI calls without an `Origin` header.
  - `10 MiB` request body limit (`413`), `10s` HTTP `ReadHeaderTimeout`, strict OAuth callback `state` / duplicate-parameter checks, and shell-metacharacter validation on Conda paths.

## Connecting Open WebUI to the Built-in Server

1. Open **Server (API Router)** via `Ctrl+N` → **Server (API Router)**.
2. Click **Manage Google** or **Manage ChatGPT** and connect an account.
3. Click **Start Server** and **Copy Endpoint** (`http://127.0.0.1:20128/v1`).
4. In Open WebUI, go to **Admin Settings → Connections → OpenAI API**, add a connection with that URL, and leave **API Key** empty.

## Keyboard Shortcuts

| Shortcut | Action |
| --- | --- |
| `Ctrl+N` | Open **New** popup (**Local Models**, **Ngrok**, **Server**) |
| `Ctrl+F` | Open **Server Controls** modal (Reload, Toggle Console, Restart, Stop, Kill & Exit) |
| ``Ctrl+` `` | Toggle between live colored Console and Open WebUI |
| `F5` | Reload current page |
| `Ctrl++` / `Ctrl+-` | Zoom In / Zoom Out (saved across restarts) |
| `Ctrl+0` | Reset zoom to default |
| `F12` | Open WebView2 DevTools |
| `Esc` | Dismiss active modal or context menu |

## Project Structure

```text
OpenWebUi/
├── main.go                    # Entry point (calls win32.Run())
├── assets/                    # icon.ico, app.rc, app.syso
├── bat/                       # build.bat, run.bat
├── dist/                      # Built exe, config/, webview_data/ (gitignored)
└── src/
    ├── config/                # Atomic JSON I/O (0600), DPAPI secrets, settings, window state
    ├── env/                   # Conda & Open WebUI auto-detection
    ├── localai/               # LM Studio, Ollama, and llama.cpp manager
    ├── ngrok/                 # ngrok detection, install/update, tunnel & log management
    ├── router/                # Built-in API router, rotation, probe, Gemini native, Codex OAuth, SIWC
    ├── server/                # Open WebUI Conda process lifecycle & health poller
    ├── theme/                 # Warm charcoal-olive color palette & table tokens
    └── win32/                 # Native Win32 + WebView2 UI, provider/router/localai/ngrok popups
```

## Build, Test & Run

### Requirements
- Windows 10/11 with Microsoft Edge WebView2 Runtime (pre-installed on Windows 11)
- Go 1.27+
- Miniconda / Anaconda (for running `open-webui serve`)

### Commands
- **Build:** Run `bat\build.bat` (outputs `dist\openwebui.exe`).
- **Run:** Run `bat\run.bat` (builds automatically if `dist\openwebui.exe` is missing).
- **Test:**
  ```powershell
  go vet ./src/router/... ./src/config/... ./src/server/... ./src/ngrok/... ./src/localai/...
  go test -v ./...
  ```

### Notes & Troubleshooting
- **Codex OAuth port `1455`:** OpenAI's Codex OAuth callback uses `http://localhost:1455/auth/callback`. If sign-in reports port `1455` is busy, close other apps using that port (e.g., Codex CLI or OmniRoute) and retry.
- **No secrets in Git:** `.env*`, `env/`, `dist/`, `config/`, `*.db`, `router.json`, and `ngrok.json` are excluded via [`.gitignore`](.gitignore). Never commit credentials or runtime config files.

## License

MIT
