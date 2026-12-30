package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// ---- the network changed: "auto" tests its servers again ----

// A picked server is kept, as on Windows: the user wants that country. Only
// "auto" moves, and it learns sooner that its server is gone after Wi-Fi
// <-> mobile data than with its own three-minute test.

var healthKick = make(chan struct{}, 1)

// kickHealth asks for a test soon (the network changed).
func kickHealth() {
	select {
	case healthKick <- struct{}{}:
	default:
	}
}

func healthLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-healthKick:
		}
		select { // let the new network settle
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
		mu.Lock()
		group := ""
		if s, tag := st.selection(); s != nil && tag == autoNode && run != nil {
			group = run.tags[nodeKey(s.ID, autoNode)]
		}
		mu.Unlock()
		if group != "" {
			testAuto(group)
		}
	}
}

// ---- all settings in one file ----

type backup struct {
	Hermes        int              `json:"hermes_backup"`
	Subs          []sub            `json:"subs"`
	SelSub        string           `json:"sel_sub,omitempty"`
	SelNode       string           `json:"sel_node,omitempty"`
	Chains        []chain          `json:"chains,omitempty"`
	Profiles      []config.Profile `json:"profiles,omitempty"`
	ActiveProfile string           `json:"active_profile,omitempty"`
	AppsMode      string           `json:"apps_mode,omitempty"`
	AppsList      []string         `json:"apps,omitempty"`
	Language      string           `json:"language,omitempty"`
	Stack         string           `json:"stack,omitempty"`
	// SubSettings: auto-update and downloads, the same on Windows
	SubSettings *subscription.Settings `json:"sub_settings,omitempty"`
	CustomLists []config.CustomList    `json:"custom_lists,omitempty"`
	GroupOrder  []string               `json:"group_order,omitempty"`
	// Device: x-hwid (nil in older files)
	Device *subscription.Device `json:"device,omitempty"`
	// DNS servers (nil in older files: the current ones stay)
	RemoteDNS *string `json:"remote_dns,omitempty"`
	DirectDNS *string `json:"direct_dns,omitempty"`
}

const deviceOS = "android"

// ExportAll returns subscriptions, chains, profiles, apps and settings as
// JSON, for another phone. It holds the subscription links: keep it private.
func ExportAll() string {
	mu.Lock()
	defer mu.Unlock()
	b := backup{Hermes: 1, Subs: st.Subs, SelSub: st.SelSub, SelNode: st.SelNode, Chains: st.Chains,
		Profiles: st.Profiles, ActiveProfile: st.ActiveProfile, AppsMode: st.AppsMode, AppsList: st.AppsList,
		Language: st.Language, Stack: st.Stack, SubSettings: &st.SubSettings, CustomLists: st.CustomLists,
		Device: &subscription.Device{OS: deviceOS, ID: st.DeviceID, Secret: st.DeviceSecret}, GroupOrder: st.GroupOrder, RemoteDNS: &st.RemoteDNS, DirectDNS: &st.DirectDNS}
	data, _ := json.MarshalIndent(b, "", "  ")
	return string(data)
}

// ImportAll replaces everything with a file from ExportAll.
func ImportAll(text string) error {
	var b backup
	if err := json.Unmarshal([]byte(text), &b); err != nil || b.Hermes == 0 {
		return errors.New(i18n.T("not a Hermes settings file", "это не файл настроек Hermes"))
	}
	for _, p := range b.Profiles {
		if err := config.ValidateRouting(p.Routing()); err != nil {
			return err
		}
	}
	mu.Lock()
	st.Subs, st.SelSub, st.SelNode, st.Chains = b.Subs, b.SelSub, b.SelNode, b.Chains
	st.Profiles, st.ActiveProfile, st.AppsMode, st.AppsList = b.Profiles, b.ActiveProfile, b.AppsMode, b.AppsList
	if b.Language != "" {
		st.Language = b.Language
		i18n.Set(st.lang())
	}
	if b.Stack != "" || b.SubSettings == nil { // a file from Windows has no stack: keep this one
		st.Stack, settings.Stack = b.Stack, b.Stack
	}
	if b.SubSettings != nil {
		old := st.SubSettings
		st.SubSettings = *b.SubSettings
		if b.Device == nil { // the file knows nothing of these
			st.SubSettings.HideDevice, st.SubSettings.OwnDevice = old.HideDevice, old.OwnDevice
		}
		if !b.Device.For(deviceOS) { // another device: this one keeps its name
			st.SubSettings.DeviceModel = old.DeviceModel
		}
	}
	if b.Device.For(deviceOS) {
		st.DeviceID = b.Device.ID
		if b.Device.Secret != "" {
			st.DeviceSecret = b.Device.Secret
		}
	}
	for i, x := range st.Subs {
		if x.DeviceID != "" {
			st.Subs[i].DeviceID = b.Device.OwnID(deviceOS, x.DeviceID, st.deviceSecret(), x.URL)
		}
	}
	st.CustomLists, st.GroupOrder = b.CustomLists, b.GroupOrder
	if b.RemoteDNS != nil && config.ValidateDNS(*b.RemoteDNS) == nil {
		st.RemoteDNS = *b.RemoteDNS
	}
	if b.DirectDNS != nil && config.ValidateDNS(*b.DirectDNS) == nil {
		st.DirectDNS = *b.DirectDNS
	}
	config.SetCustomLists(st.CustomLists)
	clear(delays)
	err := st.save()
	mu.Unlock()
	return afterRoutingChange(err)
}

// ---- connections ----

type connView struct {
	ID       string `json:"id"`
	Host     string `json:"host"`    // the domain, else the address
	Network  string `json:"network"` // tcp, udp
	Outbound string `json:"outbound"`
	Rule     string `json:"rule"`
	Up       int64  `json:"up"`
	Down     int64  `json:"down"`
	Seconds  int64  `json:"seconds"`
}

// Connections lists the open connections, newest first, as JSON.
func Connections() string {
	mu.Lock()
	c := clash
	mu.Unlock()
	out := []connView{}
	if c != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		r, err := c.Connections(ctx)
		cancel()
		if err == nil {
			for _, x := range r.Connections {
				host := x.Metadata.Host
				if host == "" {
					host = x.Metadata.DestinationIP
				}
				if x.Metadata.DestinationPort != "" {
					host += ":" + x.Metadata.DestinationPort
				}
				v := connView{ID: x.ID, Host: host, Network: x.Metadata.Network, Rule: x.Rule,
					Up: x.Upload, Down: x.Download, Seconds: int64(time.Since(x.Start).Seconds())}
				if len(x.Chains) > 0 {
					v.Outbound = x.Chains[0]
				}
				out = append(out, v)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seconds < out[j].Seconds })
	data, _ := json.Marshal(out)
	return string(data)
}

// CloseConnections closes one connection, or all with "".
func CloseConnections(id string) error {
	mu.Lock()
	c := clash
	mu.Unlock()
	if c == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if id == "" {
		return c.CloseAllConnections(ctx)
	}
	return c.CloseConnection(ctx, id)
}
