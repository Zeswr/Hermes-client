package app

import (
	"encoding/json"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/killswitch"
)

// Kill switch: from Connect until Disconnect or Quit, traffic outside the
// tunnel is blocked. A crashed core, a reconnect or a killed Hermes keep the
// block; see package killswitch for what stays reachable.

// killSwitchConfigLocked derives the exceptions from the config about to run
// (its TUN addresses) and the active profile's "direct" rules. Folders of
// direct rules are returned separately: expanding them walks the disk, which
// must not happen under the lock.
func (s *Service) killSwitchConfigLocked(cfg []byte) (killswitch.Config, []string) {
	c := killswitch.Config{CoreExe: s.opts.Binary, TunLocal: tunPrefixes(cfg)}
	if s.runXray != nil { // it reaches its servers outside the TUN, as the core does
		c.DirectApps = append(c.DirectApps, s.runXray.Exe)
	}
	if s.p.SubSettings.Direct { // subscriptions downloaded past the tunnel
		if exe, err := os.Executable(); err == nil {
			c.DirectApps = append(c.DirectApps, exe)
		}
	}
	var folders []string
	for _, r := range s.p.activeProfile().Rules {
		if !r.Enabled || r.Action != config.ActionDirect {
			continue
		}
		for _, p := range r.Processes {
			switch config.ProcessKind(p) { // WFP needs full paths, not names
			case config.ProcessPath:
				c.DirectApps = append(c.DirectApps, p)
			case config.ProcessFolder:
				folders = append(folders, p)
			}
		}
		for _, ip := range r.IPs {
			if strings.HasPrefix(ip, "geoip:") {
				continue
			}
			if p, err := parsePrefix(ip); err == nil {
				c.DirectNets = append(c.DirectNets, p)
			}
		}
	}
	return c, folders
}

// Limits for listing programs in folders of direct rules: a game library can
// hold hundreds of thousands of files.
const (
	folderScanEntries = 50000
	folderScanExes    = 1000
)

// exesIn lists .exe files under the folders, within the limits.
func exesIn(folders []string) []string {
	var out []string
	seen := 0
	for _, root := range folders {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			seen++
			if seen > folderScanEntries || len(out) >= folderScanExes {
				return filepath.SkipAll
			}
			if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".exe") {
				out = append(out, p)
			}
			return nil
		})
	}
	return out
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		return netip.ParsePrefix(s)
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// tunPrefixes reads the TUN addresses of any sing-box config.
func tunPrefixes(cfg []byte) []netip.Prefix {
	var c struct {
		Inbounds []struct {
			Type    string   `json:"type"`
			Address []string `json:"address"`
		} `json:"inbounds"`
	}
	_ = json.Unmarshal(cfg, &c)
	var out []netip.Prefix
	for _, in := range c.Inbounds {
		if in.Type != "tun" {
			continue
		}
		for _, a := range in.Address {
			if p, err := netip.ParsePrefix(a); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

func (s *Service) enableKillSwitch(cfg []byte) error {
	s.mu.Lock()
	noTUN := s.noTUNLocked()
	s.mu.Unlock()
	if !s.opts.KillSwitch || noTUN { // without a TUN everything else would be cut off
		return nil
	}
	s.mu.Lock()
	kc, folders := s.killSwitchConfigLocked(cfg)
	s.mu.Unlock()
	kc.DirectApps = append(kc.DirectApps, exesIn(folders)...)
	if err := killswitch.Enable(kc); err != nil {
		return i18n.E("the kill switch could not be turned on, not connecting: %w",
			"не удалось включить kill switch, подключение отменено: %w", err)
	}
	s.mu.Lock()
	s.ksActive, s.ksCfg = true, cfg
	s.mu.Unlock()
	return nil
}

// refreshKillSwitch replaces the rules for the running config after a
// setting they depend on changed.
func (s *Service) refreshKillSwitch() error {
	s.mu.Lock()
	cfg := s.ksCfg
	s.mu.Unlock()
	if cfg == nil {
		return nil
	}
	return s.enableKillSwitch(cfg)
}

func (s *Service) disableKillSwitch() error {
	if !s.opts.KillSwitch {
		return nil
	}
	if err := killswitch.Disable(); err != nil {
		return i18n.E("the kill switch could not be turned off: %w", "не удалось снять kill switch: %w", err)
	}
	s.mu.Lock()
	s.ksActive = false
	s.mu.Unlock()
	return nil
}
