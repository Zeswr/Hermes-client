package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"hermes/internal/i18n"
)

// Routing profiles are shared as JSON files or clipboard text. Import also
// takes rules from v2rayN (its exported rules and routing items), which
// follow the Xray routing format, and Xray configs themselves.

const shareFormat = "hermes-routing"

type sharedProfile struct {
	Name            string      `json:"name"`
	RemoteDNSForAll bool        `json:"remote_dns_for_all,omitempty"`
	Rules           []RouteRule `json:"rules"`
}

type shareFile struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Profiles []sharedProfile `json:"profiles"`
}

// HasPaths reports rules that name programs by path: they show the layout
// of one's disk and mean nothing on another computer.
func HasPaths(p Profile) bool {
	for _, r := range p.Rules {
		for _, x := range r.Processes {
			if ProcessKind(x) != ProcessName {
				return true
			}
		}
	}
	return false
}

// ExportProfiles writes profiles in the sharing format. withoutPaths drops
// programs given by path or folder (names stay); rules left with no
// conditions are dropped too.
func ExportProfiles(ps []Profile, withoutPaths bool) ([]byte, error) {
	f := shareFile{Format: shareFormat, Version: 1}
	for _, p := range ps {
		sp := sharedProfile{Name: p.Name, RemoteDNSForAll: p.RemoteDNSForAll, Rules: []RouteRule{}}
		for _, r := range p.Rules {
			if withoutPaths {
				var keep []string
				for _, x := range r.Processes {
					if ProcessKind(x) == ProcessName {
						keep = append(keep, x)
					}
				}
				r.Processes = keep
				if !hasConditions(r) {
					continue
				}
			}
			sp.Rules = append(sp.Rules, r)
		}
		f.Profiles = append(f.Profiles, sp)
	}
	return json.MarshalIndent(f, "", "  ")
}

// Imported is what ParseProfiles found: profiles without IDs, and notes on
// what could not be taken over.
type Imported struct {
	Profiles []Profile
	Skipped  []string
}

// ParseProfiles reads the sharing format, v2rayN rules or routing items, or
// an Xray config with routing rules.
func ParseProfiles(data []byte) (*Imported, error) {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	var v any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, errors.New(i18n.T("not a routing file: expected JSON (Hermes, v2rayN or Xray)",
			"это не файл роутинга: ожидается JSON (Hermes, v2rayN или Xray)"))
	}
	if m, ok := v.(map[string]any); ok && str(get(m, "format")) == shareFormat {
		return parseShared(data)
	}
	im := &Imported{}
	im.fromV2Ray(v)
	if len(im.Profiles) == 0 {
		return nil, errors.New(i18n.T("no routing rules found in it", "правил роутинга в нём не найдено"))
	}
	return im, nil
}

func parseShared(data []byte) (*Imported, error) {
	var f shareFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	if f.Version > 1 {
		return nil, errors.New(i18n.T("the file is from a newer Hermes; update this one",
			"файл из более новой версии Hermes — обновите эту"))
	}
	im := &Imported{}
	for _, sp := range f.Profiles {
		p := Profile{Name: strings.TrimSpace(sp.Name), RemoteDNSForAll: sp.RemoteDNSForAll, Rules: sp.Rules}
		if p.Rules == nil {
			p.Rules = []RouteRule{}
		}
		if p.Name == "" {
			p.Name = i18n.T("Imported", "Импорт")
		}
		if err := ValidateRouting(p.Routing()); err != nil {
			return nil, i18n.E("profile «%s»: %v", "профиль «%s»: %v", p.Name, err)
		}
		im.Profiles = append(im.Profiles, p)
	}
	if len(im.Profiles) == 0 {
		return nil, errors.New(i18n.T("the file has no profiles", "в файле нет профилей"))
	}
	return im, nil
}

// ---- v2rayN / Xray ----

// fromV2Ray finds rules in the shapes v2rayN and Xray use:
// a list of rules; a routing item {remarks, ruleSet}; a list of those or an
// object holding such a list; {rules: [...]} or {routing: {rules: [...]}}.
func (im *Imported) fromV2Ray(v any) {
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return
		}
		if first, ok := x[0].(map[string]any); ok && has(first, "ruleSet") {
			for _, item := range x {
				im.fromV2Ray(item)
			}
			return
		}
		im.addProfile("v2rayN", x)
	case map[string]any:
		switch {
		case has(x, "ruleSet"):
			rules := get(x, "ruleSet")
			if s, ok := rules.(string); ok { // v2rayN keeps the rules as a JSON string
				var parsed any
				dec := json.NewDecoder(strings.NewReader(s))
				dec.UseNumber()
				if dec.Decode(&parsed) != nil {
					im.Skipped = append(im.Skipped, i18n.F("«%s»: unreadable rules", "«%s»: не удалось прочитать правила", str(get(x, "remarks"))))
					return
				}
				rules = parsed
			}
			list, _ := rules.([]any)
			im.addProfile(or(str(get(x, "remarks")), "v2rayN"), list)
		case has(x, "rules"):
			list, _ := get(x, "rules").([]any)
			im.addProfile(or(str(get(x, "remarks")), "Xray"), list)
		case has(x, "routing"):
			im.fromV2Ray(get(x, "routing"))
		default:
			for _, val := range x { // e.g. a template {"routingItems": [...]}
				if list, ok := val.([]any); ok && len(list) > 0 {
					if first, ok := list[0].(map[string]any); ok && has(first, "ruleSet") {
						im.fromV2Ray(list)
					}
				}
			}
		}
	}
}

func (im *Imported) addProfile(name string, list []any) {
	p := Profile{Name: name, Rules: []RouteRule{}}
	for i, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		r, notes := ruleFromV2Ray(m, i+1)
		for _, n := range notes {
			im.Skipped = append(im.Skipped, fmt.Sprintf("%s / %s", name, n))
		}
		if r != nil {
			p.Rules = append(p.Rules, *r)
		}
	}
	if len(p.Rules) > 0 {
		im.Profiles = append(im.Profiles, p)
	}
}

// ruleFromV2Ray converts one rule. Parts Hermes can't express are dropped
// with a note; a rule left with nothing to match is skipped whole.
func ruleFromV2Ray(m map[string]any, n int) (*RouteRule, []string) {
	name := strings.TrimSpace(str(get(m, "remarks")))
	if name == "" {
		name = i18n.F("Rule %d", "Правило %d", n)
	}
	var notes []string
	skip := func(why string) (*RouteRule, []string) {
		return nil, append(notes, i18n.F("«%s» skipped: %s", "«%s» пропущено: %s", name, why))
	}
	drop := func(v string) {
		notes = append(notes, i18n.F("«%s»: dropped %q", "«%s»: убрано %q", name, v))
	}
	if len(strs(get(m, "inboundTag"))) > 0 {
		return skip(i18n.T("applies to a v2rayN inbound", "относится к внутреннему inbound v2rayN"))
	}
	if str(get(m, "balancerTag")) != "" {
		return skip(i18n.T("balancers are not supported", "балансировщики не поддерживаются"))
	}
	r := RouteRule{Name: name, Enabled: true}
	if e, ok := get(m, "enabled").(bool); ok {
		r.Enabled = e
	}
	switch tag := strings.ToLower(str(get(m, "outboundTag"))); tag {
	case "proxy":
		r.Action = ActionProxy
	case "direct":
		r.Action = ActionDirect
	case "block":
		r.Action = ActionBlock
	default:
		return skip(i18n.F("outbound %q is not proxy/direct/block", "выход %q — не proxy/direct/block", tag))
	}

	onlyPrivate := false
	for _, d := range strs(get(m, "domain")) {
		if v, ok := domainFromV2Ray(d); ok && valid(RouteRule{Action: r.Action, Domains: []string{v}}) {
			r.Domains = append(r.Domains, v)
		} else {
			drop(d)
		}
	}
	for _, ip := range strs(get(m, "ip")) {
		low := strings.ToLower(ip)
		switch {
		case low == "geoip:private":
			onlyPrivate = true // LAN always goes direct in Hermes
			continue
		case strings.HasPrefix(low, "geoip:"):
			ip = low
			if rfOnlyIPs[strings.TrimPrefix(low, "geoip:")] {
				ip = "rf-" + low
			}
		}
		if valid(RouteRule{Action: r.Action, IPs: []string{ip}}) {
			r.IPs = append(r.IPs, ip)
		} else {
			drop(ip)
		}
	}
	for _, p := range strs(get(m, "port")) {
		if valid(RouteRule{Action: r.Action, Ports: []string{p}}) {
			r.Ports = append(r.Ports, p)
		} else {
			drop(p)
		}
	}
	for _, p := range strs(get(m, "process")) {
		if valid(RouteRule{Action: r.Action, Processes: []string{p}}) {
			r.Processes = append(r.Processes, p)
		} else {
			drop(p)
		}
	}
	for _, p := range strs(get(m, "protocol")) {
		if p = strings.ToLower(p); valid(RouteRule{Action: r.Action, Protocols: []string{p}}) {
			r.Protocols = append(r.Protocols, p)
		} else {
			drop(p)
		}
	}
	switch nw := strings.ReplaceAll(strings.ToLower(str(get(m, "network"))), " ", ""); nw {
	case "tcp", "udp":
		r.Network = nw
	case "", "tcp,udp", "udp,tcp":
	default:
		drop(nw)
	}
	if !hasConditions(r) {
		if onlyPrivate {
			return skip(i18n.T("local addresses always go direct in Hermes", "локальные адреса в Hermes и так идут напрямую"))
		}
		return skip(i18n.T("nothing left that Hermes can match", "не осталось условий, которые понимает Hermes"))
	}
	if err := validateRule(r); err != nil {
		return skip(err.Error())
	}
	return &r, notes
}

// domainFromV2Ray maps Xray domain syntax: a plain string is a substring
// match there, "domain:" a domain with subdomains.
func domainFromV2Ray(d string) (string, bool) {
	d = strings.TrimSpace(d)
	kind, v, ok := strings.Cut(d, ":")
	if !ok {
		return "keyword:" + d, d != ""
	}
	switch kind {
	case "domain":
		return v, v != ""
	case "full", "keyword", "regexp":
		return d, v != ""
	case "geosite":
		v = strings.ToLower(v)
		if rfOnlySites[v] {
			return "rf-geosite:" + v, true
		}
		return "geosite:" + v, v != ""
	}
	return "", false // ext:, dotless: and others
}

// Lists only runetfreedom has: v2rayN users of its geosite.dat/geoip.dat
// write them as geosite:/geoip:.
var (
	rfOnlySites = map[string]bool{"ru-blocked": true, "ru-blocked-all": true, "refilter": true,
		"antifilter-download": true, "antifilter-download-community": true,
		"ru-available-only-inside": true, "category-media-ru-blocked": true}
	rfOnlyIPs = map[string]bool{"ru-blocked": true, "ru-blocked-community": true, "ru-whitelist": true}
)

func hasConditions(r RouteRule) bool {
	return len(r.Domains)+len(r.IPs)+len(r.Ports)+len(r.Processes)+len(r.Protocols) > 0 || r.Network != ""
}

func valid(r RouteRule) bool { return validateRule(r) == nil }

// get looks a key up ignoring case: v2rayN versions differ in it.
func get(m map[string]any, key string) any {
	if v, ok := m[key]; ok {
		return v
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return nil
}

func has(m map[string]any, key string) bool { return get(m, key) != nil }

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}

// strs reads a list, a comma-separated string ("443,1000-2000") or a number.
func strs(v any) []string {
	var out []string
	add := func(s string) {
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if s := str(e); s != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	case string:
		add(x)
	case json.Number:
		if _, err := strconv.Atoi(x.String()); err == nil {
			out = append(out, x.String())
		}
	}
	return out
}
