package app

import (
	"encoding/json"
	"errors"
	"time"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// All servers and settings in one file, the same as the Android apps write
// (android/go/mobile/extras.go): subscriptions, chains, routing profiles,
// the picked server, language, subscription settings. It holds the
// subscription links and server keys: it is not to be shared.

type backupFile struct {
	Hermes        int                    `json:"hermes_backup"`
	Subs          []backupSub            `json:"subs"`
	SelSub        string                 `json:"sel_sub,omitempty"`
	SelNode       string                 `json:"sel_node,omitempty"`
	Chains        []Chain                `json:"chains,omitempty"`
	Profiles      []config.Profile       `json:"profiles,omitempty"`
	ActiveProfile string                 `json:"active_profile,omitempty"`
	Language      string                 `json:"language,omitempty"`
	SubSettings   *subscription.Settings `json:"sub_settings,omitempty"`
	CustomLists   []config.CustomList    `json:"custom_lists,omitempty"`
	GroupOrder    []string               `json:"group_order,omitempty"`
	// Device: x-hwid (nil in older files)
	Device *subscription.Device `json:"device,omitempty"`
	// DNS servers (nil in older files: the current ones stay)
	RemoteDNS *string `json:"remote_dns,omitempty"`
	DirectDNS *string `json:"direct_dns,omitempty"`
}

type backupSub struct {
	ID      string                 `json:"id"`
	Name    string                 `json:"name"`
	URL     string                 `json:"url,omitempty"`
	Nodes   []subscription.Node    `json:"nodes"`
	Updated time.Time              `json:"updated"`
	Info    *subscription.UserInfo `json:"info,omitempty"`
	Ordered bool                   `json:"ordered,omitempty"`
	// DeviceID: its own x-hwid, if any
	DeviceID string `json:"device_id,omitempty"`
}

const deviceOS = "windows"

// ExportAll is the file's content. Complete sing-box configs are left out:
// the phone can't run them.
func (s *Service) ExportAll() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.p.SubSettings
	b := backupFile{Hermes: 1, SelSub: s.p.SelectedSub, SelNode: s.p.SelectedNode, Chains: s.p.Chains,
		Profiles: s.p.Profiles, ActiveProfile: s.p.ActiveProfile, Language: s.p.Language, SubSettings: &set,
		CustomLists: s.p.CustomLists, GroupOrder: s.p.GroupOrder,
		Device: &subscription.Device{OS: deviceOS, ID: s.p.DeviceID, Secret: s.p.DeviceSecret}, RemoteDNS: &s.p.Settings.RemoteDNS, DirectDNS: &s.p.Settings.DirectDNS}
	for _, x := range s.p.Subs {
		if x.Result == nil || x.full() {
			continue
		}
		b.Subs = append(b.Subs, backupSub{ID: x.ID, Name: x.Name, URL: x.URL, Nodes: x.Result.Nodes,
			Updated: x.Updated, Info: x.Info, Ordered: x.Ordered, DeviceID: x.DeviceID})
	}
	data, _ := json.MarshalIndent(b, "", "  ")
	return string(data)
}

// ImportAll replaces the servers, chains and profiles with a file from
// ExportAll (here or on the phone); the core restarts with them.
func (s *Service) ImportAll(text string) error {
	var b backupFile
	if err := json.Unmarshal([]byte(text), &b); err != nil || b.Hermes == 0 {
		return errors.New(i18n.T("not a Hermes settings file", "это не файл настроек Hermes"))
	}
	for _, p := range b.Profiles {
		if err := config.ValidateRouting(p.Routing()); err != nil {
			return err
		}
	}
	for _, d := range []*string{b.RemoteDNS, b.DirectDNS} {
		if d != nil {
			if err := config.ValidateDNS(*d); err != nil {
				return err
			}
		}
	}
	subs := make([]Sub, 0, len(b.Subs))
	for _, x := range b.Subs {
		if x.ID == "" || x.ID == chainsID {
			continue
		}
		kind := subscription.KindLinks
		for _, n := range x.Nodes {
			if n.Link == "" {
				kind = subscription.KindOutbounds
			}
		}
		subs = append(subs, Sub{ID: x.ID, Name: x.Name, URL: x.URL, Updated: x.Updated, Info: x.Info, Ordered: x.Ordered, DeviceID: x.DeviceID,
			Result: &subscription.Result{Kind: kind, Nodes: x.Nodes}})
	}
	s.mu.Lock()
	s.p.Subs, s.p.Chains = subs, b.Chains
	s.p.SelectedSub, s.p.SelectedNode = b.SelSub, b.SelNode
	if len(b.Profiles) > 0 {
		s.p.Profiles = b.Profiles
		s.p.ActiveProfile = b.ActiveProfile
		if s.p.ActiveProfile == "" || !hasProfile(s.p.Profiles, s.p.ActiveProfile) {
			s.p.ActiveProfile = s.p.Profiles[0].ID
		}
	}
	if b.Language == i18n.EN || b.Language == i18n.RU {
		s.p.Language = b.Language
		i18n.Set(b.Language)
	}
	if b.SubSettings != nil {
		old := s.p.SubSettings
		s.p.SubSettings = *b.SubSettings
		if b.Device == nil { // the file knows nothing of these
			s.p.SubSettings.HideDevice, s.p.SubSettings.OwnDevice = old.HideDevice, old.OwnDevice
		}
		if !b.Device.For(deviceOS) { // another device: this one keeps its name
			s.p.SubSettings.DeviceModel = old.DeviceModel
		}
	}
	if b.Device.For(deviceOS) {
		s.p.DeviceID = b.Device.ID
		if b.Device.Secret != "" {
			s.p.DeviceSecret = b.Device.Secret
		}
	}
	for i, x := range s.p.Subs {
		if x.DeviceID != "" {
			s.p.Subs[i].DeviceID = b.Device.OwnID(deviceOS, x.DeviceID, s.deviceSecretLocked(), x.URL)
		}
	}
	s.p.CustomLists, s.p.GroupOrder = b.CustomLists, b.GroupOrder
	if b.RemoteDNS != nil {
		s.p.Settings.RemoteDNS = *b.RemoteDNS
	}
	if b.DirectDNS != nil {
		s.p.Settings.DirectDNS = *b.DirectDNS
	}
	config.SetCustomLists(s.p.CustomLists)
	clear(s.delays)
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.reconnect()
}

func hasProfile(ps []config.Profile, id string) bool {
	for _, p := range ps {
		if p.ID == id {
			return true
		}
	}
	return false
}

// ShareLinks are the links of a subscription's servers, one per line, or
// of one server (tag not ""); servers without a link are left out.
func (s *Service) ShareLinks(subID, tag string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub := s.p.sub(subID)
	if sub == nil || sub.Result == nil {
		return "", errNoSub(subID)
	}
	var out []string
	for _, n := range sub.Result.Nodes {
		if (tag == "" || n.Tag == tag) && n.ShareLink() != "" {
			out = append(out, n.ShareLink())
		}
	}
	if len(out) == 0 {
		return "", errors.New(i18n.T("no link to copy: the server came from a JSON subscription or was added before links were kept (refresh the subscription or add it again)",
			"нечего копировать: сервер из JSON-подписки или добавлен до того, как Hermes стал хранить ссылки (обновите подписку или добавьте заново)"))
	}
	text := out[0]
	for _, l := range out[1:] {
		text += "\n" + l
	}
	return text, nil
}
