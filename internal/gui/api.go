package gui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"hermes/internal/app"
	"hermes/internal/clashapi"
	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/subscription"
	"hermes/internal/update"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// API is what the frontend may call (Call.ByName("hermes/internal/gui.API.X")).
// It exposes only UI actions of app.Service, not its lifecycle.
type API struct {
	app       *application.App
	window    *application.WebviewWindow
	svc       *app.Service
	autostart bool
	reconnect bool // started by an update: connect again if Hermes was connected
	emit      func(name string, data any)
}

// ServiceStartup is called by Wails once the application is running.
func (a *API) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	app.Logf("gui: running")
	a.svc.SetEmitter(a.emit)
	go a.svc.Startup(a.autostart || a.reconnect)
	return nil
}

// ServiceShutdown stops the core when the app quits.
func (a *API) ServiceShutdown() error {
	quitting.Store(true)
	a.svc.Shutdown()
	return nil
}

func (a *API) Status() app.Status { return a.svc.Status() }
func (a *API) CheckUpdate() error { return a.svc.CheckUpdate() }

// OpenReleasePage opens a Hermes release on GitHub in the browser.
func (a *API) OpenReleasePage(url string) error {
	// GitHub names are case-insensitive: compare them that way
	prefix := "https://github.com/" + update.Repo + "/"
	if len(url) < len(prefix) || !strings.EqualFold(url[:len(prefix)], prefix) {
		return nil
	}
	return openURL(url)
}

// OpenSupport opens the support page of a subscription's service.
func (a *API) OpenSupport(subID, shown string) error {
	return openShown(a.svc.SupportLink(subID), shown)
}

// OpenMessageLink opens a link of the message of a subscription's service.
func (a *API) OpenMessageLink(subID string, link int, shown string) error {
	return openShown(a.svc.MessageLink(subID, link), shown)
}

// openShown opens a service's link if it is the one the user was shown and
// agreed to: a refresh meanwhile may have brought another.
func openShown(link, shown string) error {
	if link == "" || subscription.SupportLink(shown) != link {
		return errors.New(i18n.T("the link has changed, try again", "ссылка изменилась, попробуйте ещё раз"))
	}
	return openURL(link)
}

// InstallUpdate downloads the newer Hermes, then quits into it: the core
// stops, the files are replaced and the new hermes.exe starts (and connects
// again if Hermes was connected).
func (a *API) InstallUpdate() error {
	dir, err := a.svc.DownloadUpdate()
	if err != nil {
		return err
	}
	quitting.Store(true)
	a.window.Hide()
	go func() {
		a.svc.Shutdown()
		if err := app.ApplyUpdate(dir); err != nil {
			ErrorBox("Hermes", i18n.T("The update could not be installed: ", "Не удалось установить обновление: ")+err.Error())
			if exe, e := os.Executable(); e == nil {
				_ = app.Restart(exe)
			}
		}
		a.app.Quit()
	}()
	return nil
}
func (a *API) Connect() error                     { return a.svc.Connect() }
func (a *API) Disconnect() error                  { return a.svc.Disconnect() }
func (a *API) ReconnectNow() error                { return a.svc.ReconnectNow() }
func (a *API) Reconnect() error                   { return a.svc.Reconnect() }
func (a *API) SelectNode(subID, tag string) error { return a.svc.SelectNode(subID, tag) }
func (a *API) DeleteNode(subID, tag string) error { return a.svc.DeleteNode(subID, tag) }
func (a *API) EditNode(subID, tag, link string) (string, error) {
	return a.svc.EditNode(subID, tag, link)
}
func (a *API) MoveNode(subID, tag string, delta int) error { return a.svc.MoveNode(subID, tag, delta) }
func (a *API) PingNodes() (map[string]int, error)          { return a.svc.PingNodes() }

func (a *API) RefreshSubscription(id string) error      { return a.svc.RefreshSubscription(id) }
func (a *API) DeleteSubscription(id string) error       { return a.svc.DeleteSubscription(id) }
func (a *API) RenameSubscription(id, name string) error { return a.svc.RenameSubscription(id, name) }
func (a *API) SetMTU(mtu int) error                     { return a.svc.SetMTU(mtu) }
func (a *API) SetStack(stack string) error              { return a.svc.SetStack(stack) }
func (a *API) SetVLESSCore(core string) error           { return a.svc.SetVLESSCore(core) }
func (a *API) SetGroupOrder(ids []string) error         { return a.svc.SetGroupOrder(ids) }
func (a *API) SetNodeOrder(subID string, tags []string) error {
	return a.svc.SetNodeOrder(subID, tags)
}
func (a *API) AddCustomList(name, link string) error { return a.svc.AddCustomList(name, link) }
func (a *API) DeleteCustomList(name string) error    { return a.svc.DeleteCustomList(name) }
func (a *API) SetProxyOnly(on bool) error            { return a.svc.SetProxyOnly(on) }
func (a *API) SetDNS(remote, direct string) error    { return a.svc.SetDNS(remote, direct) }
func (a *API) SetTimeZoneSync(on bool) error         { return a.svc.SetTimeZoneSync(on) }
func (a *API) SetRegionSync(on bool) error           { return a.svc.SetRegionSync(on) }
func (a *API) SetSubSettings(auto bool, minutes int, direct bool, userAgent string) error {
	return a.svc.SetSubSettings(auto, minutes, direct, userAgent)
}

// TakeNotice waits until the user can see it: Hermes often sits in the tray.
func (a *API) TakeNotice() string {
	if a.window == nil || !a.window.IsVisible() || a.window.IsMinimised() {
		return ""
	}
	return a.svc.TakeNotice()
}
func (a *API) SetDevice(send bool, model string) error         { return a.svc.SetDevice(send, model) }
func (a *API) SetOwnDevice(on bool) error                      { return a.svc.SetOwnDevice(on) }
func (a *API) NewDeviceName(twoWords bool) error               { return a.svc.NewDeviceName(twoWords) }
func (a *API) DeleteChain(name string) error                   { return a.svc.DeleteChain(name) }
func (a *API) EditChain(name string, hops []app.NodeRef) error { return a.svc.EditChain(name, hops) }
func (a *API) AddChain(hops []app.NodeRef) error               { return a.svc.AddChain(hops) }
func (a *API) SetActiveProfile(id string) error                { return a.svc.SetActiveProfile(id) }
func (a *API) DeleteProfile(id string) error                   { return a.svc.DeleteProfile(id) }
func (a *API) SetLanguage(lang string) error                   { return a.svc.SetLanguage(lang) }
func (a *API) ProfileTemplates() []config.Profile              { return a.svc.ProfileTemplates() }

func (a *API) SaveProfile(p config.Profile) (string, error) { return a.svc.SaveProfile(p) }
func (a *API) RegenerateSocksPassword() error               { return a.svc.RegenerateSocksPassword() }
func (a *API) SetAutostart(enable bool) error               { return a.svc.SetAutostart(enable) }
func (a *API) CloseConnection(id string) error              { return a.svc.CloseConnection(id) }
func (a *API) Logs() []string                               { return a.svc.Logs() }
func (a *API) AppLogs() []string                            { return a.svc.AppLogs() }
func (a *API) SetLogFile(on bool) error                     { return a.svc.SetLogFile(on) }
func (a *API) UpdateRuleSets() error                        { return a.svc.UpdateRuleSets() }

func (a *API) ImportSubscription(input string) (*app.ImportResult, error) {
	return a.svc.ImportSubscription(input)
}

func (a *API) Connections() (*clashapi.Connections, error) { return a.svc.Connections() }

// PickApps opens Explorer for the "Apps" field of a rule: several .exe files,
// or one folder (returned with a trailing "\": every program inside).
// Cancelling returns nothing.
func (a *API) PickApps(folder bool) ([]string, error) {
	d := a.app.Dialog.OpenFile().AttachToWindow(a.window).ShowHiddenFiles(false)
	if folder {
		p, err := d.CanChooseFiles(false).CanChooseDirectories(true).
			SetTitle(i18n.T("Folder: every program inside", "Папка: все программы внутри")).PromptForSingleSelection()
		if err != nil || p == "" {
			return nil, err
		}
		return []string{strings.TrimRight(p, `\/`) + `\`}, nil
	}
	return d.CanChooseFiles(true).CanChooseDirectories(false).
		SetTitle(i18n.T("Programs", "Программы")).
		AddFilter(i18n.T("Programs (*.exe)", "Программы (*.exe)"), "*.exe").PromptForMultipleSelection()
}

// ---- routing profiles: export and import ----

func (a *API) ExportProfile(id string, withoutPaths bool) (string, error) {
	return a.svc.ExportProfile(id, withoutPaths)
}

// SaveProfileFile writes an exported profile where the user picks.
// Cancelling returns "" and no error.
func (a *API) SaveProfileFile(id string, withoutPaths bool) (string, error) {
	text, err := a.svc.ExportProfile(id, withoutPaths)
	if err != nil {
		return "", err
	}
	name := fileNameRe.ReplaceAllString(a.svc.ProfileName(id), "_")
	path, err := a.app.Dialog.SaveFile().AttachToWindow(a.window).
		SetFilename("Hermes - "+name+".json").
		AddFilter(i18n.T("Routing (*.json)", "Роутинг (*.json)"), "*.json").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(path), ".json") {
		path += ".json"
	}
	return path, os.WriteFile(path, []byte(text), 0o644)
}

// SaveBackupFile writes all servers and settings where the user picks (the
// same file the phone saves). Cancelling returns "" and no error.
func (a *API) SaveBackupFile() (string, error) {
	path, err := a.app.Dialog.SaveFile().AttachToWindow(a.window).
		SetFilename("hermes-backup.json").
		AddFilter(i18n.T("Hermes settings (*.json)", "Настройки Hermes (*.json)"), "*.json").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(path), ".json") {
		path += ".json"
	}
	return path, os.WriteFile(path, []byte(a.svc.ExportAll()), 0o600)
}

// LoadBackupFile replaces servers and settings with a picked file (from
// here or the phone). Cancelling returns false and no error.
func (a *API) LoadBackupFile() (bool, error) {
	path, err := a.app.Dialog.OpenFile().AttachToWindow(a.window).
		CanChooseFiles(true).CanChooseDirectories(false).
		SetTitle(i18n.T("Load settings", "Загрузить настройки")).
		AddFilter(i18n.T("Hermes settings (*.json)", "Настройки Hermes (*.json)"), "*.json").
		AddFilter(i18n.T("All files", "Все файлы"), "*.*").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return true, a.svc.ImportAll(string(data))
}

// ShareLinks: the links of a subscription's servers, or of one (tag).
func (a *API) ShareLinks(subID, tag string) (string, error) { return a.svc.ShareLinks(subID, tag) }

// ImportProfiles takes text (from the clipboard).
func (a *API) ImportProfiles(text string) (*app.RoutingImport, error) {
	return a.svc.ImportProfiles([]byte(text))
}

// ImportProfilesFile opens Explorer for a routing file (Hermes, v2rayN or
// Xray JSON). Cancelling returns nil and no error.
func (a *API) ImportProfilesFile() (*app.RoutingImport, error) {
	path, err := a.app.Dialog.OpenFile().AttachToWindow(a.window).
		CanChooseFiles(true).CanChooseDirectories(false).
		SetTitle(i18n.T("Import routing", "Импорт роутинга")).
		AddFilter(i18n.T("Routing (*.json)", "Роутинг (*.json)"), "*.json").
		AddFilter(i18n.T("All files", "Все файлы"), "*.*").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if err != nil {
		return nil, err
	}
	return a.svc.ImportProfiles(data)
}

// ---- subscriptions from files ----

// ImportResult of one file, sent to the page as the "file-import" event.
type FileImport struct {
	File   string            `json:"file"`
	Result *app.ImportResult `json:"result,omitempty"`
	Error  string            `json:"error,omitempty"`
}

// ImportSubscriptionFile opens Explorer for a subscription file: share
// links, base64 or sing-box JSON. Cancelling returns nil and no error.
func (a *API) ImportSubscriptionFile() (*app.ImportResult, error) {
	path, err := a.app.Dialog.OpenFile().AttachToWindow(a.window).
		CanChooseFiles(true).CanChooseDirectories(false).
		SetTitle(i18n.T("Subscription or config", "Подписка или конфиг")).
		AddFilter(i18n.T("Subscriptions and configs", "Подписки и конфиги"), "*.txt;*.json;*.conf;*.sub").
		AddFilter(i18n.T("All files", "Все файлы"), "*.*").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, err
	}
	return a.importFile(path)
}

func (a *API) importFile(path string) (*app.ImportResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 10<<20))
	if err != nil {
		return nil, err
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return a.svc.ImportFile(string(data), name)
}

// importFiles imports files dropped onto the window, one by one, and tells
// the page how each went.
func (a *API) importFiles(paths []string) {
	for _, p := range paths {
		r, err := a.importFile(p)
		ev := FileImport{File: filepath.Base(p), Result: r}
		if err != nil {
			ev.Error = err.Error()
		}
		if a.emit != nil {
			a.emit("file-import", ev)
		}
	}
}

// characters Windows doesn't allow in file names
var fileNameRe = regexp.MustCompile(`[<>:"/\|?*\x00-\x1f]`)
