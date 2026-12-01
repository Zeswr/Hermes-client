package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"

	"hermes/internal/i18n"
	"hermes/internal/update"
)

// A newer Hermes on GitHub: the app checks at start (at most twice a day)
// and from Settings. The phone opens the apk's link in the browser; the TV
// downloads it here (checked against its SHA-256) and the Java side puts it
// in Download.

var (
	updMu       sync.Mutex
	updFound    *update.Asset
	updProgress atomic.Int32
)

func updateAsset(app, v string) string {
	if app == "tv" {
		return update.AssetTV(v)
	}
	return update.AssetAndroid(v)
}

// UpdateCheck asks GitHub for the latest release. It returns "" when current
// (the app's versionName) is the latest, else {"version", "page", "url",
// "name"}: the release notes and the apk.
// app is "phone" or "tv".
func UpdateCheck(current, app string) (string, error) {
	rel, err := update.Latest(context.Background())
	if err != nil {
		return "", err
	}
	a := rel.Asset(updateAsset(app, rel.Version))
	updMu.Lock()
	defer updMu.Unlock()
	updFound = nil
	if !update.Newer(rel.Version, current) || a == nil {
		return "", nil
	}
	updFound = a
	out, _ := json.Marshal(map[string]string{"version": rel.Version, "page": rel.Page, "url": a.URL, "name": a.Name})
	return string(out), nil
}

// UpdateDownload saves the apk UpdateCheck found into dir and returns its
// path; UpdateProgress tells how far it is (0..100).
func UpdateDownload(dir string) (string, error) {
	updMu.Lock()
	a := updFound
	updMu.Unlock()
	if a == nil {
		return "", errors.New(i18n.T("no update to install", "нет обновления для установки"))
	}
	updProgress.Store(0)
	path := filepath.Join(dir, a.Name)
	err := update.Download(context.Background(), a, path, func(p int) { updProgress.Store(int32(p)) })
	if err != nil {
		return "", err
	}
	return path, nil
}

func UpdateProgress() int { return int(updProgress.Load()) }
