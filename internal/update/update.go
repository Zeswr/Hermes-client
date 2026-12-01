// Package update finds a newer Hermes among the GitHub releases and downloads
// its file, checked against the SHA-256 GitHub keeps for it.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"hermes/internal/i18n"
)

// Repo holds the releases: tag "v1.2.3", files named as in Asset*.
const Repo = "Zeswr/Hermes-client"

// API is the GitHub API root (tests point it elsewhere).
var API = "https://api.github.com"

// The files of a release, by platform.
func AssetWindows(v string) string { return "Hermes-" + v + ".zip" }
func AssetAndroid(v string) string { return "Hermes-Android-" + v + ".apk" }
func AssetTV(v string) string      { return "Hermes-TV-" + v + ".apk" }

type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Release struct {
	Version string  `json:"version"` // "1.2.3"
	Page    string  `json:"page"`    // the release on github.com: what's new
	Notes   string  `json:"notes"`
	Assets  []Asset `json:"assets"`
}

// Asset is the release's file with that name, nil without one.
func (r *Release) Asset(name string) *Asset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

var client = &http.Client{Timeout: 5 * time.Minute}

// Latest is the newest published release (drafts and pre-releases are not
// offered).
func Latest(ctx context.Context) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", API+"/repos/"+Repo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Hermes")
	resp, err := client.Do(req)
	if err != nil {
		return nil, i18n.E("GitHub is unreachable: %w", "GitHub недоступен: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, i18n.E("no releases yet", "релизов пока нет")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.E("GitHub answered %s", "GitHub ответил %s", resp.Status)
	}
	var gh struct {
		Tag    string `json:"tag_name"`
		Page   string `json:"html_url"`
		Body   string `json:"body"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"` // "sha256:<hex>"
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&gh); err != nil {
		return nil, fmt.Errorf("GitHub: %w", err)
	}
	v := strings.TrimPrefix(gh.Tag, "v")
	if _, ok := parse(v); !ok {
		return nil, i18n.E("unexpected release tag %q", "непонятный тег релиза %q", gh.Tag)
	}
	r := &Release{Version: v, Page: gh.Page, Notes: gh.Body}
	for _, a := range gh.Assets {
		sum, _ := strings.CutPrefix(a.Digest, "sha256:")
		r.Assets = append(r.Assets, Asset{Name: a.Name, URL: a.URL, Size: a.Size, SHA256: strings.ToLower(sum)})
	}
	return r, nil
}

// Newer: version a is later than b ("1.10.0" > "1.9.2"); false when either
// isn't x.y.z.
func Newer(a, b string) bool {
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// Code is Android's versionCode for v: major*10000 + minor*100 + patch.
func Code(v string) int {
	x, ok := parse(v)
	if !ok {
		return 0
	}
	return x[0]*10000 + x[1]*100 + x[2]
}

func parse(v string) ([3]int, bool) {
	var x [3]int
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return x, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 99 && i > 0 {
			return x, false
		}
		x[i] = n
	}
	return x, true
}

// Download saves the asset to path, reporting progress (0..100) on the way,
// and keeps it only if its size and SHA-256 are the ones GitHub published.
func Download(ctx context.Context, a *Asset, path string, progress func(percent int)) error {
	if len(a.SHA256) != 64 {
		return i18n.E("the release has no checksum for %s", "у релиза нет контрольной суммы для %s", a.Name)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Hermes")
	resp, err := client.Do(req)
	if err != nil {
		return i18n.E("download failed: %w", "не удалось скачать: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return i18n.E("download failed: %s", "не удалось скачать: %s", resp.Status)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), &counter{r: io.LimitReader(resp.Body, a.Size+1), total: a.Size, progress: progress})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != a.Size {
		err = i18n.E("download incomplete: %d of %d bytes", "скачано не полностью: %d из %d байт", n, a.Size)
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		err = errors.New(i18n.T("the downloaded file is damaged (checksum differs)", "скачанный файл повреждён (контрольная сумма не совпала)"))
	}
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

type counter struct {
	r        io.Reader
	done     int64
	total    int64
	last     int
	progress func(int)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.done += int64(n)
	if c.progress != nil && c.total > 0 {
		if pct := int(c.done * 100 / c.total); pct != c.last {
			c.last = pct
			c.progress(min(pct, 100))
		}
	}
	return n, err
}
