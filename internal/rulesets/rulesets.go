// Package rulesets downloads the geosite:/geoip: lists (sing-box binary
// rule-sets) through a running core and keeps them as local files, for the
// Windows app and the Android one.
package rulesets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hermes/internal/config"
	"hermes/internal/i18n"
)

// Lists are refreshed once a day: checked on connect and every hour while
// connected.
const (
	MaxAge = 24 * time.Hour
	Check  = time.Hour
)

// Present: the list is downloaded.
func Present(dir, tag string) bool {
	fi, err := os.Stat(config.RuleSetPath(dir, tag))
	return err == nil && fi.Size() > 0
}

// Stale: missing or older than MaxAge.
func Stale(dir, tag string) bool {
	fi, err := os.Stat(config.RuleSetPath(dir, tag))
	return err != nil || time.Since(fi.ModTime()) > MaxAge
}

// Download fetches rule-sets through proxyURL (the core's own
// mixed inbound, so the download goes through the selected server).
// It returns the tags that failed with the first error.
func Download(ctx context.Context, dir, proxyURL string, sets []config.RuleSet) (failed []string, firstErr error) {
	proxy, err := url.Parse(proxyURL)
	if err != nil {
		return nil, err
	}
	hc := &http.Client{Timeout: 90 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for _, rs := range sets {
		if err := download(ctx, hc, dir, rs); err != nil {
			failed = append(failed, rs.Tag)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return failed, firstErr
}

func download(ctx context.Context, hc *http.Client, dir string, rs config.RuleSet) error {
	if rs.URL == "" {
		return i18n.E("%s: no such list (add it in the routing settings)", "%s: такого списка нет (добавьте его в настройках роутинга)", rs.Tag)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rs.URL, nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", rs.Tag, err)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	resp.Body.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", rs.Tag, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return i18n.E("%s: no such list", "%s: такого списка нет", rs.Tag)
	}
	if resp.StatusCode != http.StatusOK {
		return i18n.E("%s: server replied %s", "%s: сервер ответил %s", rs.Tag, resp.Status)
	}
	// binary rule-set; a list of the user's own may be a source one (JSON)
	// or plain text, kept as a source rule-set
	ext := ".srs"
	if !bytes.HasPrefix(data, []byte("SRS")) { // binary rule-set magic
		if !strings.HasPrefix(rs.Tag, "list-") {
			return i18n.E("%s: not a rule-set", "%s: получен не rule-set", rs.Tag)
		}
		if data, err = SourceRuleSet(data); err != nil {
			return fmt.Errorf("%s: %w", rs.Tag, err)
		}
		ext = ".json"
	}
	base := filepath.Join(dir, rs.Tag)
	if err := os.WriteFile(base+ext+".tmp", data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(base+ext+".tmp", base+ext); err != nil {
		return err
	}
	other := map[string]string{".srs": ".json", ".json": ".srs"}[ext]
	_ = os.Remove(base + other) // the list changed its kind
	return nil
}

// SourceRuleSet turns a downloaded list into a sing-box source rule-set:
// a source rule-set (JSON) is checked, plain text is one entry per line
// (domain, full:/keyword:/regexp: domain, IP, subnet; # comments).
func SourceRuleSet(data []byte) ([]byte, error) {
	if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '{' {
		var src struct {
			Version int               `json:"version"`
			Rules   []json.RawMessage `json:"rules"`
		}
		if err := json.Unmarshal(t, &src); err != nil || src.Version == 0 || len(src.Rules) == 0 {
			return nil, errors.New(i18n.T("JSON that is not a sing-box rule-set", "JSON, но не rule-set sing-box"))
		}
		return t, nil
	}
	rule := map[string][]string{}
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if i := strings.IndexAny(line, "#;"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		key, v := "domain_suffix", line
		switch {
		case strings.HasPrefix(line, "full:"):
			key, v = "domain", line[5:]
		case strings.HasPrefix(line, "keyword:"):
			key, v = "domain_keyword", line[8:]
		case strings.HasPrefix(line, "regexp:"):
			key, v = "domain_regex", line[7:]
		case strings.HasPrefix(line, "domain:"):
			v = line[7:]
		default:
			if _, err := netip.ParsePrefix(line); err == nil {
				key = "ip_cidr"
			} else if a, err := netip.ParseAddr(line); err == nil {
				key, v = "ip_cidr", netip.PrefixFrom(a, a.BitLen()).String()
			} else if strings.ContainsAny(line, " \t/<>") {
				continue // not a list line (an HTML page, a header)
			}
		}
		rule[key] = append(rule[key], strings.TrimPrefix(v, "."))
		n++
	}
	if n == 0 {
		return nil, errors.New(i18n.T("the list is empty or not a list", "список пуст или это не список"))
	}
	// one rule per kind: a rule's fields are ANDed in sing-box, rules ORed
	var rules []any
	for _, k := range []string{"domain", "domain_suffix", "domain_keyword", "domain_regex", "ip_cidr"} {
		if len(rule[k]) > 0 {
			rules = append(rules, map[string]any{k: rule[k]})
		}
	}
	return json.MarshalIndent(map[string]any{"version": 3, "rules": rules}, "", " ")
}

// ModTime is when a list was downloaded (zero if it wasn't).
func ModTime(dir, tag string) time.Time {
	fi, err := os.Stat(config.RuleSetPath(dir, tag))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
