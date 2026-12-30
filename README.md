# OpenWebUi Desktop

A lightweight, frameless Go desktop wrapper for [Open WebUI](https://github.com/open-webui/open-webui) on Windows with an embedded Microsoft Edge WebView2 view, custom warm charcoal-olive dark UI, Conda environment auto-detection, and low-RAM controls.

## Features

- **Custom Frameless Window:** `34px` dark title bar with custom Minimize, Maximize/Restore, and Close buttons, edge/corner resizing, Windows 11 rounded corners, and a live server status dot (`gray` = stopped, `yellow` = starting, `green` = running).
- **Persistent Window & Zoom State:** Saves window position, size, maximized state, and zoom level to `dist/config/`.
- **Cross-Device Conda & Open WebUI Detection:** Automatically scans `PATH`, `~/.conda/environments.txt`, Conda `envs/`, standard install folders, and all available drives (`C:`–`Z:`).
- **Setup Helper:** Guides you to download Miniconda if Conda is missing, or lets you **Browse...** / **Install Open WebUI** (Python 3.11 via `conda-forge`) if Conda is present.
- **Color-Syntaxed Console:** Embedded `RICHEDIT50W` console with invisible scrollbar and terminal-style coloring (`INFO` blue, `OK` green, `WARN` yellow, `ERROR` red).
- **Embedded WebView2 (HiDPI):** Per-Monitor DPI Awareness v2, persistent session data (`dist/webview_data/`), live URL pill in the title bar, hidden status bar hover popup, and external links opened in your default browser.
- **Dark Custom Menus:** Theme-matched right-click menu (**Cut**, **Copy**, **Paste**, **Zoom In/Out**, **DevTools**) and centered `Ctrl+F` **Server Controls** modal.
- **In-App Low-RAM Settings:** Toggle CPU/PyTorch thread limits, local embedding model, web search, image generation, community sharing, arena models, auto-start, and minimize-to-tray.
- **System Tray & Single-Instance Guard:** Optional minimize-to-tray with **Open / Stop Server / Exit** menu and prevents duplicate app instances.

## Keyboard Shortcuts

| Shortcut | Action |
| --- | --- |
| `Ctrl+N` | Open **New** popup with button to launch the separate **Local Models** window |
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
├── dist/                      # Built executable, config/, webview_data/ (gitignored)
└── src/
    ├── config/                # io.go, settings.go, window.go
    ├── env/                   # detect.go (Conda & Open WebUI auto-detection)
    ├── localai/               # config.go, detect.go, manager.go (LM Studio, Ollama, llama.cpp)
    ├── server/                # server.go (start, stop, install, health poller)
    ├── theme/                 # theme.go (color palette)
    └── win32/                 # api.go, app.go, console.go, localai_window.go, settings.go, shell.go, tray.go, webview.go
```

## Build & Run

- **Build:** Run `bat\build.bat` (outputs `dist\openwebui.exe`).
- **Run:** Run `bat\run.bat` (builds automatically if `dist\openwebui.exe` is missing).

### Requirements
- Windows 10/11 with Microsoft Edge WebView2 Runtime (pre-installed on Windows 11)
- Go 1.27+ (to build from source)
- Miniconda / Anaconda (for running `open-webui serve`)
