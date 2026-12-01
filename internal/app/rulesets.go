package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/rulesets"
)

// Rule-sets (geosite:/geoip: lists) are downloaded by the app through the
// running core and handed to it as local files. With remote rule-sets
// sing-box refuses to start when a download fails (dead node, no network
// yet); this way the core always starts, rules whose lists are missing are
// left out, and a reconnect switches them on once the lists are here.
// Newer copies of lists the core uses are picked up by it without a restart:
// sing-box reloads a local rule-set when its file is replaced.

func (s *Service) ruleSetDir() string { return filepath.Join(s.opts.DataDir, "rules") }

// afterConnect fetches missing or stale rule-sets in the background.
func (s *Service) afterConnect() { go func() { _ = s.updateRuleSets(false) }() }

// watchRuleSets keeps the lists fresh while connected.
func (s *Service) watchRuleSets(ctx context.Context) {
	t := time.NewTicker(rulesets.Check)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = s.updateRuleSets(false)
		}
	}
}

// UpdateRuleSets downloads all lists the profiles use now, however fresh.
func (s *Service) UpdateRuleSets() error {
	if !s.running() {
		return errors.New(i18n.T("lists are downloaded through the server: connect first",
			"списки скачиваются через сервер — сначала подключитесь"))
	}
	return s.updateRuleSets(true)
}

// updateRuleSets downloads the lists of all profiles that are missing or
// older than a day (all of them with force) through the running core, and
// reconnects if the running config had to leave rules out for lack of one.
func (s *Service) updateRuleSets(force bool) error {
	s.mu.Lock()
	if s.ruleSetBusy {
		s.mu.Unlock()
		return nil
	}
	c := s.settingsLocked()
	missing := append([]string{}, s.missingLists...)
	dir := s.ruleSetDir()
	var todo []config.RuleSet
	for _, rs := range config.AllRuleSets(s.p.Profiles) {
		if force || rulesets.Stale(dir, rs.Tag) {
			todo = append(todo, rs)
		}
	}
	if len(todo) == 0 {
		s.mu.Unlock()
		return nil
	}
	s.ruleSetBusy = true
	s.mu.Unlock()
	s.emitStatus()

	proxy := (&url.URL{Scheme: "socks5", User: url.UserPassword(config.SocksUser, c.SocksPassword),
		Host: fmt.Sprintf("127.0.0.1:%d", c.MixedPort)}).String()
	_, err := rulesets.Download(context.Background(), dir, proxy, todo)
	s.mu.Lock()
	s.ruleSetBusy = false
	s.ruleSetErr = ""
	if err != nil {
		s.ruleSetErr = err.Error()
	}
	s.mu.Unlock()
	// reconnect only if a list the running config lacked has arrived
	for _, tag := range missing {
		if rulesets.Present(dir, tag) {
			_ = s.reconnect()
			return err
		}
	}
	s.emitStatus()
	return err
}

// ListsView: the geosite/geoip lists the profiles use.
type ListsView struct {
	Total   int       `json:"total"`
	Missing int       `json:"missing"`          // not downloaded yet
	Updated time.Time `json:"updated,omitzero"` // the oldest downloaded copy
	Busy    bool      `json:"busy"`
	Error   string    `json:"error,omitempty"`
	// InUse: the lists the profiles' rules name ("geosite:category-ru");
	// Custom: the user's own lists
	InUse  []string            `json:"in_use"`
	Custom []config.CustomList `json:"custom"`
}

func (s *Service) listsLocked() ListsView {
	v := ListsView{Busy: s.ruleSetBusy, Error: s.ruleSetErr, InUse: []string{},
		Custom: append([]config.CustomList{}, s.p.CustomLists...)}
	dir := s.ruleSetDir()
	for _, rs := range config.AllRuleSets(s.p.Profiles) {
		v.Total++
		v.InUse = append(v.InUse, config.ListName(rs.Tag))
		fi, err := os.Stat(config.RuleSetPath(dir, rs.Tag))
		if err != nil || fi.Size() == 0 {
			v.Missing++
			continue
		}
		if v.Updated.IsZero() || fi.ModTime().Before(v.Updated) {
			v.Updated = fi.ModTime()
		}
	}
	return v
}
