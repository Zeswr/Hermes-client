package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// Persisted is everything the app keeps between runs (state.json).
type Persisted struct {
	Settings      config.Settings  `json:"settings"`
	Profiles      []config.Profile `json:"profiles"`
	ActiveProfile string           `json:"active_profile"`
	Language      string           `json:"language"`
	Subs          []Sub            `json:"subscriptions"`
	SelectedSub   string           `json:"selected_sub,omitempty"`
	SelectedNode  string           `json:"selected_node,omitempty"`

	// single subscription of earlier versions, moved into Subs on load
	OldSubURL     string               `json:"subscription_url,omitempty"`
	OldSub        *subscription.Result `json:"subscription,omitempty"`
	OldSubUpdated time.Time            `json:"subscription_updated,omitzero"`
	// WasConnected makes an autostart launch reconnect.
	WasConnected bool `json:"was_connected"`
	// TunTurn numbers the TUN adapter's name; TunLeft: the last core did not
	// stop by itself, so the next one takes another name (tunname.go).
	TunTurn int  `json:"tun_turn,omitempty"`
	TunLeft bool `json:"tun_left,omitempty"`
	// Countries: exit country of each server (by nodeKey) as Cloudflare
	// saw it on the last ping test, "DE".
	Countries map[string]string `json:"countries,omitempty"`
	// Chains: servers traffic goes through in order (chains.go).
	Chains []Chain `json:"chains,omitempty"`
	// SubSettings: auto-update, how subscriptions are downloaded.
	SubSettings subscription.Settings `json:"sub_settings,omitzero"`
	// DeviceID: this installation's x-hwid (subscription.NewDeviceID),
	// made on the first start; a backup returns it on Windows only.
	DeviceID string `json:"device_id,omitempty"`
	// DeviceSecret makes the subscriptions' own IDs; never sent.
	DeviceSecret string `json:"device_secret,omitempty"`
	// Moved: new hosts of subscriptions, until the user is told (TakeNotice).
	Moved []string `json:"moved,omitempty"`
	// CustomLists: the user's own lists, list:name in rules.
	CustomLists []config.CustomList `json:"custom_lists,omitempty"`
	// ProxyOnly: no TUN, no kill switch; apps use the local proxy link.
	ProxyOnly bool `json:"proxy_only,omitempty"`
	// GroupOrder: the groups' IDs in the order the user put them.
	GroupOrder []string `json:"group_order,omitempty"`
	// TZSync: Windows takes the server's time zone while connected;
	// TZRestore is Windows' own one, kept while it is changed.
	TZSync    bool   `json:"tz_sync,omitempty"`
	TZRestore string `json:"tz_restore,omitempty"`
	// RegionSync: Windows takes the server's country while connected;
	// RegionRestore is Windows' own one and RegionSet the one it has instead,
	// kept while it is changed.
	RegionSync    bool   `json:"region_sync,omitempty"`
	RegionRestore string `json:"region_restore,omitempty"`
	RegionSet     string `json:"region_set,omitempty"`
	// LogFile: the journal is written to data\hermes.log too.
	LogFile bool `json:"log_file,omitempty"`
}

func (p *Persisted) activeProfile() config.Profile {
	for _, pr := range p.Profiles {
		if pr.ID == p.ActiveProfile {
			return pr
		}
	}
	return p.Profiles[0]
}

// store keeps Persisted in state.dat, encrypted with DPAPI: it holds
// subscription links (account tokens), server passwords and local secrets.
// state.json is the plaintext file of earlier versions, read once and removed.
type store struct{ dir string }

func (s store) path() string       { return filepath.Join(s.dir, "state.dat") }
func (s store) legacyPath() string { return filepath.Join(s.dir, "state.json") }

// read returns the saved state; legacy reports it came from state.json.
func (s store) read() (data []byte, legacy bool, err error) {
	enc, err := os.ReadFile(s.path())
	if err == nil {
		data, err = unprotect(enc)
		if err != nil {
			return nil, false, i18n.E("state.dat can't be decrypted (another Windows user?): %w",
				"state.dat не расшифровывается (другой пользователь Windows?): %w", err)
		}
		return data, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	data, err = os.ReadFile(s.legacyPath())
	return data, true, err
}

func (s store) load() (*Persisted, error) {
	p := &Persisted{Settings: config.DefaultSettings(), Language: i18n.EN}
	data, legacy, err := s.read()
	if errors.Is(err, os.ErrNotExist) {
		p.Profiles, p.ActiveProfile = config.DefaultProfiles(), config.ProfileRU
		return p, s.save(p) // first run: persist the generated secrets
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, p); err != nil {
		return nil, err
	}
	// fill values added in newer versions
	def := config.DefaultSettings()
	if p.Settings.SocksPassword == "" {
		p.Settings.SocksPassword = def.SocksPassword
	}
	if p.Settings.ClashSecret == "" {
		p.Settings.ClashSecret = def.ClashSecret
	}
	if p.Settings.MTU == 0 {
		p.Settings.MTU = def.MTU
	}
	if p.Settings.MixedPort == 0 {
		p.Settings.MixedPort = def.MixedPort
	}
	if p.Settings.ClashPort == 0 {
		p.Settings.ClashPort = def.ClashPort
	}
	if p.Settings.PingPort == 0 {
		p.Settings.PingPort = def.PingPort
	}
	if p.Language == "" {
		p.Language = i18n.EN
	}
	if len(p.Profiles) == 0 {
		migrateRouting(data, p)
	}
	if p.OldSub != nil && len(p.Subs) == 0 {
		p.Subs = []Sub{{ID: "sub1", Name: subName("", p.OldSubURL, 1), AutoName: true, URL: p.OldSubURL, Result: p.OldSub, Updated: p.OldSubUpdated}}
		p.SelectedSub, p.SelectedNode = "sub1", p.Settings.Selected
	}
	p.OldSub, p.OldSubURL, p.OldSubUpdated = nil, "", time.Time{}
	p.Settings.Selected = "" // the selection lives in SelectedSub/SelectedNode
	if !slices.ContainsFunc(p.Profiles, func(pr config.Profile) bool { return pr.ID == p.ActiveProfile }) {
		p.ActiveProfile = p.Profiles[0].ID
	}
	if legacy { // encrypt now and drop the plaintext file
		if err := s.save(p); err != nil {
			return nil, err
		}
		if err := os.Remove(s.legacyPath()); err != nil {
			return nil, err
		}
	}
	config.SetCustomLists(p.CustomLists)
	return p, nil
}

// migrateRouting turns earlier formats into profiles:
// v1 had a "routing" switch and "direct_processes"; v2 had one rule list
// ("routing_rules") with an on/off switch. The rules become the RU profile,
// "off" becomes the active "Everything via proxy" profile.
func migrateRouting(data []byte, p *Persisted) {
	var old struct {
		Settings struct {
			V2        *config.Routing `json:"routing_rules"`
			Routing   *bool           `json:"routing"`
			RemoteDNS bool            `json:"remote_dns_for_all"`
			Direct    []string        `json:"direct_processes"`
		} `json:"settings"`
	}
	_ = json.Unmarshal(data, &old)
	p.Profiles, p.ActiveProfile = config.DefaultProfiles(), config.ProfileRU
	ru := &p.Profiles[0]

	switch {
	case old.Settings.V2 != nil:
		ru.Rules, ru.RemoteDNSForAll = old.Settings.V2.Rules, old.Settings.V2.RemoteDNSForAll
		if !old.Settings.V2.Enabled {
			p.ActiveProfile = config.ProfileProxyAll
		}
	case old.Settings.Routing != nil:
		ru.RemoteDNSForAll = old.Settings.RemoteDNS
		if len(old.Settings.Direct) > 0 {
			ru.Rules = append([]config.RouteRule{{Name: i18n.T("Direct apps", "Программы напрямую"), Enabled: true,
				Action: config.ActionDirect, Processes: old.Settings.Direct}}, ru.Rules...)
		}
		if !*old.Settings.Routing {
			p.ActiveProfile = config.ProfileProxyAll
		}
	}
	if ru.Rules == nil {
		ru.Rules = []config.RouteRule{}
	}
}

func (s store) save(p *Persisted) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if data, err = protect(data); err != nil {
		return err
	}
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path())
}
