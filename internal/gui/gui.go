// Package gui is the Wails v3 shell: window, tray and the frontend.
package gui

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"hermes/internal/app"
	"hermes/internal/core"
	"hermes/internal/i18n"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed frontend
var frontend embed.FS

type Options struct {
	App        app.Options
	Autostart  bool   // launched at logon: start in the tray, reconnect
	Reconnect  bool   // started by an update: reconnect, window shown
	InstanceID string // single-instance lock; dev builds use their own
	Title      string
	// DevToolsPort opens WebView2 remote debugging on 127.0.0.1 (dev builds).
	DevToolsPort int
}

// Run shows the client and blocks until it quits.
func Run(o Options) error {
	svc, err := app.New(o.App)
	if err != nil {
		return err
	}
	i18n.Set(svc.Language())
	assets, err := fs.Sub(frontend, "frontend")
	if err != nil {
		return err
	}

	api := &API{svc: svc, autostart: o.Autostart, reconnect: o.Reconnect}
	var window *application.WebviewWindow
	showWindow := func() {
		if window != nil {
			window.Show()
			window.UnMinimise()
			window.Focus()
		}
	}

	wa := application.New(application.Options{
		Name:        "Hermes",
		Description: "Proxy client on the sing-box core",
		Icon:        AppIcon(256),
		Services:    []application.Service{application.NewService(api)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		Windows:     windowsOptions(o, svc),
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:       o.InstanceID,
			AdditionalData: map[string]string{"exe": ownExe()},
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				showWindow()
				// another copy of Hermes (a newer build in another folder):
				// it can't start while this one runs, say so
				if other := d.AdditionalData["exe"]; other != "" && !strings.EqualFold(other, ownExe()) {
					app.Logf("another Hermes was started: %s", other)
					go InfoBox("Hermes", "Hermes is already running from\n"+ownExe()+"\n\n"+
						"To use the copy you started ("+other+"), quit this one (tray icon > Quit) and start that one again.\n\n"+
						"Hermes уже запущен из\n"+ownExe()+"\n\n"+
						"Чтобы работала запущенная копия ("+other+"), закройте этот Hermes (значок в трее > Выход) и запустите ту снова.")
				}
				// a running Hermes keeps its own flags: say so, or the debug
				// log the user was asked for never appears
				if slices.Contains(d.Args, "--debug-log") && o.App.DebugLog == "" {
					go InfoBox("Hermes", "Hermes is already running without --debug-log.\n"+
						"Quit it (tray icon > Quit), then start hermes.exe --debug-log again.\n\n"+
						"Hermes уже запущен без --debug-log.\n"+
						"Закройте его (значок в трее > Выход) и снова запустите hermes.exe --debug-log.")
				}
			},
		},
	})
	cleanWebviewData(o)
	app.Logf("gui: created")
	api.app = wa

	window = wa.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            o.Title,
		Width:            480,
		Height:           700,
		MinWidth:         400,
		MinHeight:        560,
		Hidden:           o.Autostart,
		URL:              "/",
		BackgroundColour: application.NewRGB(0x07, 0x07, 0x07),
		EnableFileDrop:   true, // subscription files dropped onto the window
	})
	api.window = window
	window.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		files := e.Context().DroppedFiles()
		go api.importFiles(files)
	})
	// closing the window keeps the client running in the tray
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	tray := newTray(wa, svc, showWindow, func() { window.Hide() })
	api.emit = func(name string, data any) {
		if quitting.Load() {
			return // see quitting
		}
		wa.Event.Emit(name, data)
		if st, ok := data.(app.Status); ok && name == app.EventStatus {
			tray.update(st)
		}
	}
	return wa.Run()
}

type tray struct {
	mu   sync.Mutex // status events arrive from several goroutines
	wa   *application.App
	svc  *app.Service
	show func()
	hide func()
	t    *application.SystemTray
	last core.State
	key  string // what the menu shows now: rebuilt only on change
}

// trayServers: at most this many servers of the subscription in the menu.
const trayServers = 30

func newTray(wa *application.App, svc *app.Service, show, hide func()) *tray {
	tr := &tray{wa: wa, svc: svc, show: show, hide: hide, t: wa.SystemTray.New(), last: "-"}
	tr.t.OnClick(show)
	tr.update(svc.Status())
	return tr
}

// update relabels the tray for the state, the servers of the picked
// subscription and the current language.
func (tr *tray) update(st app.Status) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	label, col := i18n.T("Disconnected", "Отключено"), colorOff
	toggle := i18n.T("Connect", "Подключить")
	switch st.State {
	case core.StateChecking, core.StateStarting:
		label, col, toggle = i18n.T("Connecting…", "Подключение…"), colorBusy, i18n.T("Disconnect", "Отключить")
	case core.StateRunning:
		server := st.Selected
		if server == app.AutoNode {
			server = i18n.T("Auto", "Авто")
			if st.AutoNow != "" {
				server += " → " + st.AutoNow
			}
		}
		label, col, toggle = i18n.T("Connected: ", "Подключено: ")+server, colorOn, i18n.T("Disconnect", "Отключить")
	case core.StateStopping:
		label, col = i18n.T("Disconnecting…", "Отключение…"), colorBusy
	case core.StateFailed:
		label, col = i18n.T("Connection error", "Ошибка подключения"), colorFailed
	}
	if st.Reconnecting && st.State != core.StateRunning {
		label, col, toggle = i18n.T("Reconnecting…", "Переподключение…"), colorBusy, i18n.T("Disconnect", "Отключить")
	}
	tr.t.SetTooltip("Hermes — " + label)
	if st.State != tr.last {
		tr.t.SetIcon(Icon(col, 64))
		tr.last = st.State
	}

	// the picked server's subscription: its servers to switch between
	var sub *app.SubView
	for i := range st.Subs {
		if st.Subs[i].ID == st.SelectedSub {
			sub = &st.Subs[i]
		}
	}
	key := label + "\x00" + toggle + "\x00" + st.Selected + "\x00" + i18n.T("en", "ru")
	if sub != nil {
		key += "\x00" + sub.ID + "\x00" + sub.Name + fmt.Sprint(sub.CanAuto)
		for _, n := range sub.Nodes {
			key += "\x00" + n.Tag
		}
	}
	if key == tr.key {
		return
	}
	tr.key = key
	// A new menu each time: Menu.Update() would build a separate menu and
	// move the items' handles to it, so later labels never reach the tray
	// (Wails v3 beta.25).
	tr.t.SetMenu(tr.build(label, toggle, st, sub))
}

func (tr *tray) build(label, toggle string, st app.Status, sub *app.SubView) *application.Menu {
	m := tr.wa.NewMenu()
	m.Add(label).SetEnabled(false)
	m.Add(toggle).OnClick(func(*application.Context) {
		go func() {
			if st := tr.svc.Status(); st.State == core.StateRunning || st.State == core.StateStarting || st.Reconnecting {
				_ = tr.svc.Disconnect()
			} else {
				_ = tr.svc.Connect()
			}
		}()
	})
	if sub != nil && len(sub.Nodes) > 1 {
		m.AddSeparator()
		m.Add(sub.Name).SetEnabled(false)
		pick := func(tag string) func(*application.Context) {
			return func(*application.Context) { go func() { _ = tr.svc.SelectNode(sub.ID, tag) }() }
		}
		if sub.CanAuto {
			m.AddCheckbox(i18n.T("Auto", "Авто"), st.Selected == app.AutoNode).OnClick(pick(app.AutoNode))
		}
		for i, n := range sub.Nodes {
			if i == trayServers {
				break
			}
			if n.Broken {
				continue
			}
			m.AddCheckbox(n.Tag, st.Selected == n.Tag).OnClick(pick(n.Tag))
		}
	}
	m.AddSeparator()
	m.Add(i18n.T("Open window", "Открыть окно")).OnClick(func(*application.Context) { tr.show() })
	m.AddSeparator()
	m.Add(i18n.T("Quit", "Выход")).OnClick(func(*application.Context) {
		// stopping the core (and lifting the kill switch) takes a moment;
		// nothing should stay on screen meanwhile
		quitting.Store(true)
		tr.hide()
		tr.t.Hide()
		go func() {
			// off the main thread: the core's last state changes may still
			// be waiting for it
			tr.svc.Shutdown()
			tr.wa.Quit()
		}()
	})
	return m
}

// ownExe is this program's path ("" if unknown).
func ownExe() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}

// webviewDir holds the WebView2 profiles. Nothing in them is worth keeping
// (the UI is local files, state lives in state.dat), so it is wiped at every
// start.
func webviewDir(o Options) string { return filepath.Join(o.App.DataDir, "webview") }

// webviewProfile is this run's own profile: WebView2 processes left over
// from an earlier run (they outlive a killed Hermes) still hold theirs, and
// a window opened on a held profile never appears.
func webviewProfile(o Options) string {
	return filepath.Join(webviewDir(o), strconv.Itoa(os.Getpid()))
}

// webviewArgs keep WebView2 from writing caches, crash dumps and metrics and
// from downloading browser components the UI never uses.
var webviewArgs = []string{
	"--disable-gpu-shader-disk-cache",
	"--disk-cache-size=1",
	"--disable-breakpad",
	"--disable-crash-reporter",
	"--disable-component-update",
	"--disable-background-networking",
	"--no-pings",
}

func windowsOptions(o Options, svc *app.Service) application.WindowsOptions {
	w := application.WindowsOptions{
		WebviewUserDataPath:   webviewProfile(o),
		AdditionalBrowserArgs: append([]string{}, webviewArgs...),
		WndProcInterceptor:    endSession(svc),
	}
	if o.DevToolsPort != 0 {
		w.AdditionalBrowserArgs = append(w.AdditionalBrowserArgs,
			fmt.Sprintf("--remote-debugging-port=%d", o.DevToolsPort), "--remote-allow-origins=*")
	}
	return w
}

// quitting: Hermes is shutting down; the window and the tray get no more
// updates. They go through the main thread, which is busy stopping the core
// then: a status sent from the core's goroutine would wait for it while it
// waits for the core, and Hermes would hang with its process left behind
// (the next start then finds it "already running").
var quitting atomic.Bool

// endSession answers Windows' "may I shut down?" (WM_QUERYENDSESSION) with
// yes, after stopping everything right there: answered late, or with Wails'
// slow quit still running at WM_ENDSESSION, Windows lists Hermes as
// "preventing shutdown".
func endSession(svc *app.Service) func(hwnd uintptr, msg uint32, wParam, lParam uintptr) (uintptr, bool) {
	const wmQueryEndSession = 0x0011
	var once sync.Once
	return func(_ uintptr, msg uint32, _, _ uintptr) (uintptr, bool) {
		if msg != wmQueryEndSession {
			return 0, false
		}
		once.Do(func() {
			quitting.Store(true)
			svc.ShutdownNow()
		})
		return 1, true
	}
}

// cleanWebviewData runs after the single-instance check (a second instance
// exits inside application.New): only leftover WebView2 processes may still
// hold files, and what they hold stays until a later start. It also removes the profile Wails put in %APPDATA%\<exe name> by default
// in earlier versions.
func cleanWebviewData(o Options) {
	_ = removeTree(webviewDir(o))
	exe, err := os.Executable()
	dir, err2 := os.UserConfigDir()
	if err != nil || err2 != nil {
		return
	}
	old := filepath.Join(dir, filepath.Base(exe))
	if entries, err := os.ReadDir(old); err == nil && len(entries) == 1 && entries[0].Name() == "EBWebView" {
		_ = removeTree(old)
	}
}

// removeTree deletes a directory tree. os.RemoveAll (Go 1.27) fails on
// folders WebView2 created with "too many levels of symbolic links" although
// they hold no links; removing entries bottom-up with plain paths works.
func removeTree(root string) error {
	err := os.RemoveAll(root)
	if err == nil {
		return nil
	}
	var paths []string
	if werr := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		paths = append(paths, p)
		return nil
	}); werr != nil {
		if os.IsNotExist(werr) {
			return nil
		}
		return werr
	}
	slices.Reverse(paths) // children before parents
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
