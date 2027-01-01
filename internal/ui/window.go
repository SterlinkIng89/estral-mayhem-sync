//go:build windows

package ui

import (
	_ "embed"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

//go:embed assets/index.html
var indexHTML string

const (
	windowTitle  = "Estral Mayhem Sync"
	windowWidth  = 380
	windowHeight = 520

	wmClose     = 0x0010
	swHide      = 0
	swShow      = 5
	gwlpWndProc = -4
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procShowWindow       = user32.NewProc("ShowWindow")
	procSetForeground    = user32.NewProc("SetForegroundWindow")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc   = user32.NewProc("CallWindowProcW")
)

var (
	subclassMu  sync.RWMutex
	subclassMap = map[uintptr]*Window{}
	wndProcCB   = syscall.NewCallback(popupWndProc)
)

func popupWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	subclassMu.RLock()
	win := subclassMap[hwnd]
	subclassMu.RUnlock()

	if win == nil {
		return 0
	}
	if msg == wmClose && !win.closing.Load() {
		_, _, _ = procShowWindow.Call(hwnd, swHide)
		return 0
	}
	r, _, _ := procCallWindowProc.Call(win.origWndProc, hwnd, msg, wp, lp)
	return r
}

// Window manages the lazy-initialized WebView2 status popup on Windows.
type Window struct {
	callbacks Callbacks

	mu          sync.Mutex
	state       ViewState
	started     bool
	unavailable bool
	closed      bool
	closing     atomic.Bool
	wv          webview2.WebView
	hwnd        uintptr
	origWndProc uintptr
	done        chan struct{}
}

// New creates a new status popup controller. WebView2 is initialized lazily on
// the first call to Show.
func New(callbacks Callbacks) *Window {
	return &Window{
		callbacks: callbacks,
		done:      make(chan struct{}),
	}
}

// Show displays the popup window, creating it on a dedicated OS thread on
// first call. If WebView2 Runtime is unavailable, it logs once and returns.
func (w *Window) Show() {
	w.mu.Lock()
	if w.closed || w.unavailable {
		w.mu.Unlock()
		return
	}
	if !w.started {
		w.started = true
		go w.runLoop()
		w.mu.Unlock()
		return
	}
	wv := w.wv
	hwnd := w.hwnd
	w.mu.Unlock()

	if wv == nil || hwnd == 0 {
		return
	}
	wv.Dispatch(func() {
		w.pushCurrentState(wv)
		_, _, _ = procShowWindow.Call(hwnd, swShow)
		_, _, _ = procSetForeground.Call(hwnd)
	})
}

// Hide conceals the popup window without terminating the agent.
func (w *Window) Hide() {
	w.mu.Lock()
	wv := w.wv
	hwnd := w.hwnd
	w.mu.Unlock()

	if wv == nil || hwnd == 0 {
		return
	}
	wv.Dispatch(func() {
		_, _, _ = procShowWindow.Call(hwnd, swHide)
	})
}

// Update stores the latest ViewState and pushes it to the popup if open.
func (w *Window) Update(state ViewState) {
	w.mu.Lock()
	w.state = state
	wv := w.wv
	closed := w.closed
	w.mu.Unlock()

	if wv == nil || closed {
		return
	}
	wv.Dispatch(func() {
		w.pushCurrentState(wv)
	})
}

// Close destroys the popup window and stops its UI thread cleanly.
func (w *Window) Close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	started := w.started
	wv := w.wv
	w.mu.Unlock()

	if !started {
		return
	}

	w.closing.Store(true)
	if wv != nil {
		wv.Terminate()
	}
	<-w.done
}

func (w *Window) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(w.done)

	version, err := webviewloader.GetInstalledVersion()
	if err != nil || version == "" {
		log.Printf("ui: WebView2 runtime unavailable (%v); continuing in tray-only mode", err)
		w.mu.Lock()
		w.unavailable = true
		w.mu.Unlock()
		return
	}

	dataPath := ""
	if cacheDir, cacheErr := os.UserCacheDir(); cacheErr == nil {
		dataPath = filepath.Join(cacheDir, "estral-mayhem-sync", "webview2")
	}

	wv := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		DataPath:  dataPath,
		WindowOptions: webview2.WindowOptions{
			Title:  windowTitle,
			Width:  windowWidth,
			Height: windowHeight,
			Center: true,
		},
	})
	if wv == nil {
		log.Printf("ui: failed to initialize WebView2 window; continuing in tray-only mode")
		w.mu.Lock()
		w.unavailable = true
		w.mu.Unlock()
		return
	}

	wv.SetSize(windowWidth, windowHeight, webview2.HintFixed)
	hwnd := uintptr(wv.Window())
	if hwnd != 0 {
		idx := int32(gwlpWndProc)
		prev, _, _ := procSetWindowLongPtr.Call(hwnd, uintptr(idx), wndProcCB)
		w.origWndProc = prev
		subclassMu.Lock()
		subclassMap[hwnd] = w
		subclassMu.Unlock()
	}

	w.bindCallbacks(wv)
	wv.SetHtml(indexHTML)

	w.mu.Lock()
	w.wv = wv
	w.hwnd = hwnd
	closedEarly := w.closed
	w.mu.Unlock()

	if closedEarly {
		wv.Terminate()
	} else {
		w.pushCurrentState(wv)
		_, _, _ = procShowWindow.Call(hwnd, swShow)
		_, _, _ = procSetForeground.Call(hwnd)
	}

	wv.Run()

	if hwnd != 0 {
		subclassMu.Lock()
		delete(subclassMap, hwnd)
		subclassMu.Unlock()
	}
	wv.Destroy()

	w.mu.Lock()
	w.wv = nil
	w.hwnd = 0
	w.mu.Unlock()
}

func (w *Window) bindCallbacks(wv webview2.WebView) {
	bindAsync := func(name string, fn func()) {
		_ = wv.Bind(name, func() {
			if fn != nil {
				go fn()
			}
		})
	}

	bindAsync("syncNow", w.callbacks.OnSyncNow)
	bindAsync("pairAccount", w.callbacks.OnPair)
	bindAsync("openInsight", w.callbacks.OnOpenInsight)
	bindAsync("toggleAutoStart", w.callbacks.OnToggleAutoStart)
	bindAsync("toggleNotifications", w.callbacks.OnToggleNotifications)
	bindAsync("openLogs", w.callbacks.OnOpenLogs)
	bindAsync("quitApp", w.callbacks.OnQuit)
	_ = wv.Bind("requestState", func() {
		w.mu.Lock()
		state := w.state
		w.mu.Unlock()
		wv.Dispatch(func() {
			pushState(wv, state)
		})
	})
}

func (w *Window) pushCurrentState(wv webview2.WebView) {
	w.mu.Lock()
	state := w.state
	w.mu.Unlock()
	pushState(wv, state)
}

func pushState(wv webview2.WebView, state ViewState) {
	payload, err := json.Marshal(state)
	if err != nil {
		return
	}
	wv.Eval("if (window.updateState) { window.updateState(" + string(payload) + "); }")
}
