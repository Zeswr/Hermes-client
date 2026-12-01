package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/rulesets"

	"github.com/sagernet/sing-box/experimental/libbox"
)

// Routing profiles (as on Windows) and which apps use the VPN, for the phone
// app. The TV has no profiles: everything goes through the proxy there.

// Apps modes: every app through the VPN, the listed ones around it, or only
// the listed ones through it.
const (
	AppsAll    = ""
	AppsBypass = "bypass"
	AppsOnly   = "only"
)

func rulesDir() string { return filepath.Join(dataDir, "rules") }

func (st *state) activeProfile() *config.Profile {
	for i := range st.Profiles {
		if st.Profiles[i].ID == st.ActiveProfile {
			return &st.Profiles[i]
		}
	}
	return nil
}

// routingSettings puts the active profile into the settings; rules whose
// lists are not downloaded yet are left out (see updateRuleSets).
func (st *state) routingSettings(s *config.Settings) (missing []string) {
	p := st.activeProfile()
	if p == nil {
		s.Routing = config.Routing{}
		return nil
	}
	s.Routing = p.Routing()
	dir := rulesDir()
	s.RuleSetDir = dir
	s.RuleSetAvailable = func(tag string) bool { return rulesets.Present(dir, tag) }
	for _, rs := range s.Routing.RuleSets() {
		if !rulesets.Present(dir, rs.Tag) {
			missing = append(missing, rs.Tag)
		}
	}
	return missing
}

// overrides are the apps settings for the VPN interface.
func (st *state) overrides() *libbox.OverrideOptions {
	o := &libbox.OverrideOptions{}
	if len(st.AppsList) == 0 {
		return o
	}
	switch st.AppsMode {
	case AppsBypass:
		o.ExcludePackage = &stringIter{list: st.AppsList}
	case AppsOnly:
		o.IncludePackage = &stringIter{list: st.AppsList}
	}
	return o
}

// EnsureProfiles gives the phone app its first profiles (as on Windows:
// "Russia direct" active, "Everything via proxy").
func EnsureProfiles() error {
	mu.Lock()
	defer mu.Unlock()
	if st == nil || len(st.Profiles) > 0 {
		return nil
	}
	st.Profiles = config.DefaultProfiles()
	st.ActiveProfile = config.ProfileRU
	return st.save()
}

type listsView struct {
	Total   int       `json:"total"`
	Missing int       `json:"missing"`
	Updated time.Time `json:"updated,omitzero"` // the oldest downloaded copy
	Error   string    `json:"error,omitempty"`
}

type routingView struct {
	Active   string           `json:"active"`
	Profiles []config.Profile `json:"profiles"`
	Lists    listsView        `json:"lists"`
	// InUse: the lists the profiles' rules use ("geosite:category-ru");
	// Custom: the user's own lists
	InUse    []string            `json:"in_use"`
	Custom   []config.CustomList `json:"custom"`
	AppsMode string              `json:"apps_mode"`
	Apps     []string            `json:"apps"`
}

// Routing describes the profiles, the lists and the apps settings as JSON.
func Routing() string {
	mu.Lock()
	defer mu.Unlock()
	v := routingView{Active: st.ActiveProfile, Profiles: st.Profiles, AppsMode: st.AppsMode, Apps: st.AppsList,
		Lists: listsView{Error: ruleSetErr}, InUse: []string{}, Custom: st.CustomLists}
	if v.Custom == nil {
		v.Custom = []config.CustomList{}
	}
	if v.Profiles == nil {
		v.Profiles = []config.Profile{}
	}
	if v.Apps == nil {
		v.Apps = []string{}
	}
	dir := rulesDir()
	for _, rs := range config.AllRuleSets(st.Profiles) {
		v.Lists.Total++
		v.InUse = append(v.InUse, config.ListName(rs.Tag))
		if !rulesets.Present(dir, rs.Tag) {
			v.Lists.Missing++
			continue
		}
		if t := rulesets.ModTime(dir, rs.Tag); v.Lists.Updated.IsZero() || t.Before(v.Lists.Updated) {
			v.Lists.Updated = t
		}
	}
	data, _ := json.Marshal(v)
	return string(data)
}

// AddCustomList adds (or replaces, by name) a list of the user's own, used
// in rules as list:name; a link to a .srs, a source .json or plain text.
func AddCustomList(name, link string) error {
	l := config.CustomList{Name: strings.TrimSpace(name), URL: strings.TrimSpace(link)}
	if err := config.CheckCustomList(l); err != nil {
		return err
	}
	mu.Lock()
	i := slices.IndexFunc(st.CustomLists, func(c config.CustomList) bool { return c.Name == l.Name })
	if i >= 0 {
		st.CustomLists[i] = l
		_ = os.Remove(config.RuleSetPath(rulesDir(), "list-"+l.Name)) // fetched again from the new link
	} else {
		st.CustomLists = append(st.CustomLists, l)
	}
	config.SetCustomLists(st.CustomLists)
	err := st.save()
	mu.Unlock()
	return afterRoutingChange(err)
}

// DeleteCustomList removes a list of the user's own; rules naming it
// match nothing until it is back.
func DeleteCustomList(name string) error {
	mu.Lock()
	st.CustomLists = slices.DeleteFunc(st.CustomLists, func(c config.CustomList) bool { return c.Name == name })
	config.SetCustomLists(st.CustomLists)
	_ = os.Remove(config.RuleSetPath(rulesDir(), "list-"+name))
	err := st.save()
	mu.Unlock()
	return afterRoutingChange(err)
}

// SetActiveProfile switches routing ("" = none: everything via the proxy).
func SetActiveProfile(id string) error {
	mu.Lock()
	if id != "" && !slices.ContainsFunc(st.Profiles, func(p config.Profile) bool { return p.ID == id }) {
		mu.Unlock()
		return errors.New(i18n.T("no such profile", "такого профиля нет"))
	}
	st.ActiveProfile = id
	err := st.save()
	mu.Unlock()
	return afterRoutingChange(err)
}

// SaveProfile creates (empty id) or replaces a profile given as JSON and
// returns its id.
func SaveProfile(profileJSON string) (string, error) {
	var p config.Profile
	if err := json.Unmarshal([]byte(profileJSON), &p); err != nil {
		return "", err
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return "", errors.New(i18n.T("the profile needs a name", "у профиля должно быть название"))
	}
	if p.Rules == nil {
		p.Rules = []config.RouteRule{}
	}
	if err := config.ValidateRouting(p.Routing()); err != nil {
		return "", err
	}
	mu.Lock()
	if p.ID == "" {
		p.ID = config.RandomSecret(8)
		st.Profiles = append(st.Profiles, p)
	} else {
		i := slices.IndexFunc(st.Profiles, func(x config.Profile) bool { return x.ID == p.ID })
		if i < 0 {
			mu.Unlock()
			return "", errors.New(i18n.T("no such profile", "такого профиля нет"))
		}
		st.Profiles[i] = p
	}
	active := st.ActiveProfile == p.ID
	err := st.save()
	mu.Unlock()
	if !active {
		notify()
		return p.ID, err
	}
	return p.ID, afterRoutingChange(err)
}

// DeleteProfile removes a profile; deleting the active one leaves no routing.
func DeleteProfile(id string) error {
	mu.Lock()
	st.Profiles = slices.DeleteFunc(st.Profiles, func(p config.Profile) bool { return p.ID == id })
	active := st.ActiveProfile == id
	if active {
		st.ActiveProfile = ""
	}
	err := st.save()
	mu.Unlock()
	if !active {
		notify()
		return err
	}
	return afterRoutingChange(err)
}

// ImportProfiles adds the profiles in text (Hermes, v2rayN or Xray JSON) and
// returns what was added and skipped, as JSON.
func ImportProfiles(text string) (string, error) {
	im, err := config.ParseProfiles([]byte(text))
	if err != nil {
		return "", err
	}
	mu.Lock()
	taken := map[string]bool{}
	for _, p := range st.Profiles {
		taken[strings.ToLower(p.Name)] = true
	}
	var names []string
	for _, p := range im.Profiles {
		base := p.Name
		for n := 2; taken[strings.ToLower(p.Name)]; n++ {
			p.Name = fmt.Sprintf("%s %d", base, n)
		}
		taken[strings.ToLower(p.Name)] = true
		p.ID = config.RandomSecret(8)
		st.Profiles = append(st.Profiles, p)
		names = append(names, p.Name)
	}
	err = st.save()
	mu.Unlock()
	notify()
	data, _ := json.Marshal(map[string]any{"names": names, "skipped": im.Skipped})
	return string(data), err
}

// ExportProfile returns a profile in the sharing format.
func ExportProfile(id string, withoutPaths bool) (string, error) {
	mu.Lock()
	i := slices.IndexFunc(st.Profiles, func(p config.Profile) bool { return p.ID == id })
	var p config.Profile
	if i >= 0 {
		p = st.Profiles[i]
	}
	mu.Unlock()
	if i < 0 {
		return "", errors.New(i18n.T("no such profile", "такого профиля нет"))
	}
	data, err := config.ExportProfiles([]config.Profile{p}, withoutPaths)
	return string(data), err
}

// SetApps sets which apps use the VPN: mode "" (all), "bypass" or "only",
// packages as a JSON list of package names.
func SetApps(mode, packagesJSON string) error {
	switch mode {
	case AppsAll, AppsBypass, AppsOnly:
	default:
		return errors.New("unknown apps mode")
	}
	var list []string
	if err := json.Unmarshal([]byte(packagesJSON), &list); err != nil {
		return err
	}
	mu.Lock()
	st.AppsMode, st.AppsList = mode, list
	err := st.save()
	mu.Unlock()
	return afterRoutingChange(err)
}

// afterRoutingChange restarts a running core with the new settings.
func afterRoutingChange(saveErr error) error {
	if saveErr != nil {
		return saveErr
	}
	err := reload()
	notify()
	if err == nil {
		go func() { _ = updateRuleSets(false) }()
	}
	return err
}

// ---- lists ----

var (
	ruleSetBusy bool
	ruleSetErr  string
)

// UpdateRuleSets downloads all lists the profiles use, however fresh.
func UpdateRuleSets() error {
	if !Running() {
		return errors.New(i18n.T("lists are downloaded through the VPN: connect first",
			"списки скачиваются через VPN — сначала подключитесь"))
	}
	return updateRuleSets(true)
}

// updateRuleSets downloads the lists of all profiles that are missing or
// older than a day (all with force) through the running core's local
// proxy, and restarts it if the running config lacked one that arrived.
func updateRuleSets(force bool) error {
	mu.Lock()
	if ruleSetBusy || server == nil {
		mu.Unlock()
		return nil
	}
	dir := rulesDir()
	var todo []config.RuleSet
	for _, rs := range config.AllRuleSets(st.Profiles) {
		if force || rulesets.Stale(dir, rs.Tag) {
			todo = append(todo, rs)
		}
	}
	missing := append([]string{}, runMissing...)
	s := settings
	if len(todo) == 0 {
		mu.Unlock()
		return nil
	}
	ruleSetBusy = true
	mu.Unlock()

	proxy := (&url.URL{Scheme: "socks5", User: url.UserPassword(config.SocksUser, s.SocksPassword),
		Host: fmt.Sprintf("127.0.0.1:%d", s.MixedPort)}).String()
	_, err := rulesets.Download(context.Background(), dir, proxy, todo)
	mu.Lock()
	ruleSetBusy = false
	ruleSetErr = ""
	if err != nil {
		ruleSetErr = err.Error()
	}
	mu.Unlock()
	for _, tag := range missing {
		if rulesets.Present(dir, tag) {
			_ = reload()
			break
		}
	}
	notify()
	return err
}
