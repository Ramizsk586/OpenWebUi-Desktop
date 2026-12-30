package win32

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"

	"openwebui-desktop/src/config"
	"openwebui-desktop/src/server"
)

var (
	webHostHwnd   uintptr
	webView       *edge.Chromium
	webMode       bool
	zoomRestored  bool
	syntheticZoom bool
	currentURL    = "localhost:8080"
	urlMu         sync.Mutex
)

func formatDisplayURL(raw string) string {
	s := strings.TrimPrefix(raw, "http://")
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimRight(s, "/")
	if s == "" {
		return strings.TrimPrefix(server.URL(), "http://")
	}
	return s
}

func sendCtrlKey(vk uintptr) {
	if webView != nil {
		webView.Focus()
	}
	syntheticZoom = true
	procKeybdEvent.Call(vkControl, 0, 0, 0)
	procKeybdEvent.Call(vk, 0, 0, 0)
	procKeybdEvent.Call(vk, 0, keyeventfKeyUp, 0)
	procKeybdEvent.Call(vkControl, 0, keyeventfKeyUp, 0)
	syntheticZoom = false
}

func layoutWebView(hwnd uintptr) {
	if webHostHwnd == 0 {
		return
	}
	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	w := cr.right
	h := cr.bottom - titleBarHeight
	if w < 10 {
		w = 10
	}
	if h < 10 {
		h = 10
	}
	procMoveWindow.Call(webHostHwnd, 0, titleBarHeight, uintptr(w), uintptr(h), 1)
	if webView != nil {
		webView.Resize()
	}
}

func applySavedZoom() {
	steps := config.GetSettings().ZoomSteps
	if steps == 0 || webView == nil {
		return
	}
	if steps > 10 {
		steps = 10
	}
	if steps < -5 {
		steps = -5
	}
	if steps > 0 {
		for i := 0; i < steps; i++ {
			sendCtrlKey(vkOemPlus)
		}
	} else {
		for i := 0; i < -steps; i++ {
			sendCtrlKey(vkOemMinus)
		}
	}
}

func changeZoom(delta int) {
	config.UpdateSettings(func(s *config.AppSettings) {
		if delta == 0 {
			s.ZoomSteps = 0
			return
		}
		s.ZoomSteps += delta
		if s.ZoomSteps > 10 {
			s.ZoomSteps = 10
		}
		if s.ZoomSteps < -5 {
			s.ZoomSteps = -5
		}
	})
}

func showWebUI(hwnd uintptr) {
	if webMode {
		return
	}
	webMode = true
	zoomRestored = false

	if consoleHwnd != 0 {
		procShowWindow.Call(consoleHwnd, swHide)
	}

	staticClass, _ := syscall.UTF16PtrFromString("STATIC")
	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	w := cr.right
	h := cr.bottom - titleBarHeight
	if w < 10 {
		w = 10
	}
	if h < 10 {
		h = 10
	}

	webHostHwnd, _, _ = procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(staticClass)),
		0,
		wsChild|wsVisible,
		0,
		titleBarHeight,
		uintptr(w),
		uintptr(h),
		hwnd,
		0,
		hInstance,
		0,
	)

	if webHostHwnd == 0 {
		enqueueLog("[ERROR] Failed to create WebView2 host window.")
		if consoleHwnd != 0 {
			procShowWindow.Call(consoleHwnd, swShow)
		}
		webMode = false
		return
	}

	wv := edge.NewChromium()
	if exe, err := os.Executable(); err == nil {
		wv.DataPath = filepath.Join(filepath.Dir(exe), "webview_data")
	}
	if !wv.Embed(webHostHwnd) {
		enqueueLog("[ERROR] Failed to initialize WebView2 runtime.")
		procDestroyWindow.Call(webHostHwnd)
		webHostHwnd = 0
		if consoleHwnd != 0 {
			procShowWindow.Call(consoleHwnd, swShow)
		}
		webMode = false
		return
	}

	webView = wv
	if settings, err := webView.GetSettings(); err == nil && settings != nil {
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutAreDefaultContextMenusEnabled(false)
	}

	webView.MessageCallback = func(msg string) {
		switch msg {
		case "act:zoom_in":
			changeZoom(1)
			sendCtrlKey(vkOemPlus)
			return
		case "act:zoom_out":
			changeZoom(-1)
			sendCtrlKey(vkOemMinus)
			return
		case "act:devtools":
			webView.Focus()
			procKeybdEvent.Call(vkF12, 0, 0, 0)
			procKeybdEvent.Call(vkF12, 0, keyeventfKeyUp, 0)
			return
		case "act:stop_server":
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppStopServer, 0, 0)
			}
			return
		case "act:kill_server":
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppKillServer, 0, 0)
			}
			return
		case "act:restart_server":
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppRestart, 0, 0)
			}
			return
		case "act:reload_page":
			if webView != nil {
				webView.Eval(`location.reload();`)
			}
			return
		case "act:toggle_console":
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppToggleLog, 0, 0)
			}
			return
		case "act:open_local_models":
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppOpenLocalAI, 0, 0)
			}
			return
		case "act:open_ngrok":
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppOpenNgrok, 0, 0)
			}
			return
		case "act:open_server":
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppOpenServer, 0, 0)
			}
			return
		}
		if strings.HasPrefix(msg, "ext:") {
			openExternalURL(strings.TrimPrefix(msg, "ext:"))
			return
		}
		if strings.HasPrefix(msg, "url:") {
			u := formatDisplayURL(strings.TrimPrefix(msg, "url:"))
			urlMu.Lock()
			changed := u != currentURL
			currentURL = u
			urlMu.Unlock()
			if changed && mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppURLChanged, 0, 0)
			}
		}
	}

	webView.NavigationCompletedCallback = func(_ *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) {
		if !zoomRestored {
			zoomRestored = true
			applySavedZoom()
		}
	}

	webView.AcceleratorKeyCallback = func(vkey uint) bool {
		ctrlState, _, _ := procGetKeyState.Call(vkControl)
		ctrlDown := int16(ctrlState) < 0
		if ctrlDown && !syntheticZoom {
			switch vkey {
			case vkOemPlus, vkAdd:
				changeZoom(1)
				return false
			case vkOemMinus, vkSubtract:
				changeZoom(-1)
				return false
			case '0', vkNumpad0:
				changeZoom(0)
				return false
			}
		}
		if vkey == vkF && ctrlDown {
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppShowMenu, 0, 0)
			}
			return true
		}
		if vkey == vkN && ctrlDown {
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppQuickMenu, 0, 0)
			}
			return true
		}
		if vkey == vkOem3 && ctrlDown {
			if mainHwnd != 0 {
				procPostMessageW.Call(mainHwnd, wmAppToggleLog, 0, 0)
			}
			return true
		}
		if vkey == vkF5 {
			webView.Eval(`location.reload();`)
			return true
		}
		return false
	}

	webView.Init(`(function(){
		var last = '';
		function report() {
			if (location.href !== last) {
				last = location.href;
				window.chrome.webview.postMessage('url:' + last);
			}
		}
		var origPush = history.pushState;
		history.pushState = function() { origPush.apply(this, arguments); setTimeout(report, 0); };
		var origReplace = history.replaceState;
		history.replaceState = function() { origReplace.apply(this, arguments); setTimeout(report, 0); };
		window.addEventListener('popstate', report);
		window.addEventListener('hashchange', report);
		window.addEventListener('DOMContentLoaded', report);
		window.addEventListener('load', report);
		var menuEl = null;
		function hideMenu() {
			if (menuEl && menuEl.parentNode) { menuEl.parentNode.removeChild(menuEl); }
			menuEl = null;
		}
		function showMenu(x, y) {
			hideMenu();
			menuEl = document.createElement('div');
			menuEl.style.cssText = 'position:fixed;z-index:2147483647;min-width:168px;background:#24241f;border:1px solid #42423a;border-radius:8px;padding:4px 0;box-shadow:0 8px 24px rgba(0,0,0,0.45);font-family:"Segoe UI",system-ui,sans-serif;font-size:13px;color:#d4d4ce;user-select:none;';
			var items = [
				{ label: 'Cut', action: function(){ document.execCommand('cut'); } },
				{ label: 'Copy', action: function(){ document.execCommand('copy'); } },
				{ label: 'Paste', action: function(){ navigator.clipboard.readText().then(function(t){ document.execCommand('insertText', false, t); }).catch(function(){ document.execCommand('paste'); }); } },
				null,
				{ label: 'Zoom In', hint: 'Ctrl++', action: function(){ window.chrome.webview.postMessage('act:zoom_in'); } },
				{ label: 'Zoom Out', hint: 'Ctrl+-', action: function(){ window.chrome.webview.postMessage('act:zoom_out'); } },
				null,
				{ label: 'DevTools', hint: 'F12', action: function(){ window.chrome.webview.postMessage('act:devtools'); } }
			];
			items.forEach(function(it){
				if (!it) {
					var sep = document.createElement('div');
					sep.style.cssText = 'height:1px;background:#31312b;margin:4px 8px;';
					menuEl.appendChild(sep);
					return;
				}
				var row = document.createElement('div');
				row.style.cssText = 'display:flex;justify-content:space-between;align-items:center;padding:6px 14px;margin:0 4px;border-radius:4px;cursor:pointer;';
				row.textContent = it.label;
				if (it.hint) {
					var h = document.createElement('span');
					h.textContent = it.hint;
					h.style.cssText = 'color:#8a8a82;font-size:11px;margin-left:18px;';
					row.appendChild(h);
				}
				row.onmouseenter = function(){ row.style.background = '#30302a'; row.style.color = '#ecece6'; };
				row.onmouseleave = function(){ row.style.background = 'transparent'; row.style.color = '#d4d4ce'; };
				row.onmousedown = function(ev){ ev.preventDefault(); ev.stopPropagation(); hideMenu(); it.action(); };
				menuEl.appendChild(row);
			});
			document.body.appendChild(menuEl);
			var mw = menuEl.offsetWidth, mh = menuEl.offsetHeight;
			if (x + mw > window.innerWidth) x = Math.max(4, window.innerWidth - mw - 4);
			if (y + mh > window.innerHeight) y = Math.max(4, window.innerHeight - mh - 4);
			menuEl.style.left = x + 'px';
			menuEl.style.top = y + 'px';
		}
		window.addEventListener('contextmenu', function(e) {
			e.preventDefault();
			showMenu(e.clientX, e.clientY);
		});
		window.addEventListener('mousedown', function() { hideMenu(); });
		window.addEventListener('keydown', function(e) {
			if (e.key === 'Escape') { hideMenu(); hideCtrlModal(); hideQuickModal(); }
		});
		var ctrlBackdrop = null;
		function hideCtrlModal() {
			if (ctrlBackdrop && ctrlBackdrop.parentNode) { ctrlBackdrop.parentNode.removeChild(ctrlBackdrop); }
			ctrlBackdrop = null;
		}
		window.__openWebUiShowCtrlModal = function() {
			hideMenu();
			if (ctrlBackdrop) { hideCtrlModal(); return; }
			ctrlBackdrop = document.createElement('div');
			ctrlBackdrop.style.cssText = 'position:fixed;inset:0;z-index:2147483647;background:rgba(12,12,10,0.58);backdrop-filter:blur(2px);display:flex;align-items:center;justify-content:center;font-family:"Segoe UI",system-ui,sans-serif;';
			var card = document.createElement('div');
			card.style.cssText = 'width:320px;background:#24241f;border:1px solid #42423a;border-radius:12px;box-shadow:0 16px 40px rgba(0,0,0,0.55);overflow:hidden;color:#ecece6;';
			var hdr = document.createElement('div');
			hdr.style.cssText = 'display:flex;justify-content:space-between;align-items:center;padding:14px 18px;border-bottom:1px solid #31312b;font-size:14px;font-weight:600;';
			hdr.textContent = 'Server Controls';
			var xbtn = document.createElement('div');
			xbtn.textContent = '\u00d7';
			xbtn.style.cssText = 'width:26px;height:26px;display:flex;align-items:center;justify-content:center;border-radius:6px;cursor:pointer;color:#8a8a82;font-size:18px;line-height:1;';
			xbtn.onmouseenter = function(){ xbtn.style.background = '#30302a'; xbtn.style.color = '#ffffff'; };
			xbtn.onmouseleave = function(){ xbtn.style.background = 'transparent'; xbtn.style.color = '#8a8a82'; };
			xbtn.onclick = hideCtrlModal;
			hdr.appendChild(xbtn);
			card.appendChild(hdr);
			var body = document.createElement('div');
			body.style.cssText = 'padding:14px;display:flex;flex-direction:column;gap:10px;';
			function makeBtn(label, bg, hover, color, border, action) {
				var b = document.createElement('button');
				b.textContent = label;
				b.style.cssText = 'width:100%;padding:10px 14px;border-radius:8px;border:1px solid ' + border + ';background:' + bg + ';color:' + color + ';font-size:13px;font-weight:500;cursor:pointer;font-family:inherit;transition:background 0.12s;';
				b.onmouseenter = function(){ b.style.background = hover; };
				b.onmouseleave = function(){ b.style.background = bg; };
				b.onclick = function(){ hideCtrlModal(); window.chrome.webview.postMessage(action); };
				return b;
			}
			body.appendChild(makeBtn('Reload Page  (F5)', '#2a2a25', '#383830', '#ecece6', '#42423a', 'act:reload_page'));
			body.appendChild(makeBtn('Toggle Console  (Ctrl+\x60)', '#2a2a25', '#383830', '#ecece6', '#42423a', 'act:toggle_console'));
			body.appendChild(makeBtn('Restart Server', '#2a2a25', '#383830', '#ecece6', '#42423a', 'act:restart_server'));
			body.appendChild(makeBtn('Stop Server', '#2a2a25', '#383830', '#ecece6', '#42423a', 'act:stop_server'));
			body.appendChild(makeBtn('Kill Server & Exit', '#c42b1c', '#d83a2a', '#ffffff', '#c42b1c', 'act:kill_server'));
			card.appendChild(body);
			ctrlBackdrop.appendChild(card);
			ctrlBackdrop.onmousedown = function(ev){ if (ev.target === ctrlBackdrop) hideCtrlModal(); };
			document.body.appendChild(ctrlBackdrop);
		};
		var quickBackdrop = null;
		function hideQuickModal() {
			if (quickBackdrop && quickBackdrop.parentNode) { quickBackdrop.parentNode.removeChild(quickBackdrop); }
			quickBackdrop = null;
		}
		window.__openWebUiShowQuickModal = function() {
			hideMenu();
			hideCtrlModal();
			if (quickBackdrop) { hideQuickModal(); return; }
			quickBackdrop = document.createElement('div');
			quickBackdrop.style.cssText = 'position:fixed;inset:0;z-index:2147483647;background:rgba(12,12,10,0.58);backdrop-filter:blur(2px);display:flex;align-items:center;justify-content:center;font-family:"Segoe UI",system-ui,sans-serif;';
			var card = document.createElement('div');
			card.style.cssText = 'width:300px;background:#24241f;border:1px solid #42423a;border-radius:12px;box-shadow:0 16px 40px rgba(0,0,0,0.55);overflow:hidden;color:#ecece6;';
			var hdr = document.createElement('div');
			hdr.style.cssText = 'display:flex;justify-content:space-between;align-items:center;padding:14px 18px;border-bottom:1px solid #31312b;font-size:14px;font-weight:600;';
			hdr.textContent = 'New';
			var xbtn = document.createElement('div');
			xbtn.textContent = '\u00d7';
			xbtn.style.cssText = 'width:26px;height:26px;display:flex;align-items:center;justify-content:center;border-radius:6px;cursor:pointer;color:#8a8a82;font-size:18px;line-height:1;';
			xbtn.onmouseenter = function(){ xbtn.style.background = '#30302a'; xbtn.style.color = '#ffffff'; };
			xbtn.onmouseleave = function(){ xbtn.style.background = 'transparent'; xbtn.style.color = '#8a8a82'; };
			xbtn.onclick = hideQuickModal;
			hdr.appendChild(xbtn);
			card.appendChild(hdr);
			var body = document.createElement('div');
			body.style.cssText = 'padding:14px;display:flex;flex-direction:column;gap:10px;';
			var b = document.createElement('button');
			b.textContent = 'Local Models';
			b.style.cssText = 'width:100%;padding:10px 14px;border-radius:8px;border:1px solid #3898da;background:#3898da;color:#ffffff;font-size:13px;font-weight:500;cursor:pointer;font-family:inherit;transition:background 0.12s;';
			b.onmouseenter = function(){ b.style.background = '#48a6e6'; };
			b.onmouseleave = function(){ b.style.background = '#3898da'; };
			b.onclick = function(){ hideQuickModal(); window.chrome.webview.postMessage('act:open_local_models'); };
			body.appendChild(b);
			var nb = document.createElement('button');
			nb.textContent = 'Ngrok (Public Link)';
			nb.style.cssText = 'width:100%;padding:10px 14px;border-radius:8px;border:1px solid #42423a;background:#2a2a25;color:#ecece6;font-size:13px;font-weight:500;cursor:pointer;font-family:inherit;transition:background 0.12s;';
			nb.onmouseenter = function(){ nb.style.background = '#383830'; };
			nb.onmouseleave = function(){ nb.style.background = '#2a2a25'; };
			nb.onclick = function(){ hideQuickModal(); window.chrome.webview.postMessage('act:open_ngrok'); };
			body.appendChild(nb);
			var sb = document.createElement('button');
			sb.textContent = 'Server (API Router)';
			sb.style.cssText = 'width:100%;padding:10px 14px;border-radius:8px;border:1px solid #42423a;background:#2a2a25;color:#ecece6;font-size:13px;font-weight:500;cursor:pointer;font-family:inherit;transition:background 0.12s;';
			sb.onmouseenter = function(){ sb.style.background = '#383830'; };
			sb.onmouseleave = function(){ sb.style.background = '#2a2a25'; };
			sb.onclick = function(){ hideQuickModal(); window.chrome.webview.postMessage('act:open_server'); };
			body.appendChild(sb);
			card.appendChild(body);
			quickBackdrop.appendChild(card);
			quickBackdrop.onmousedown = function(ev){ if (ev.target === quickBackdrop) hideQuickModal(); };
			document.body.appendChild(quickBackdrop);
		};
		window.addEventListener('click', function(e) {
			setTimeout(report, 80);
			var a = e.target && e.target.closest ? e.target.closest('a[href]') : null;
			if (!a) return;
			try {
				var u = new URL(a.href, location.href);
				if ((u.protocol === 'http:' || u.protocol === 'https:') && u.hostname !== 'localhost' && u.hostname !== '127.0.0.1') {
					e.preventDefault();
					e.stopPropagation();
					window.chrome.webview.postMessage('ext:' + u.href);
				}
			} catch (_) {}
		}, true);
		window.addEventListener('resize', hideMenu);
		report();
	})();`)

	webView.Resize()
	webView.Show()
	procSetWindowPos.Call(webHostHwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	url := server.URL()
	urlMu.Lock()
	currentURL = formatDisplayURL(url)
	urlMu.Unlock()
	webView.Navigate(url)
	invalidateAll(hwnd)
}
