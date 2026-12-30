package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"hermes/internal/i18n"
)

// Validate checks tag references that `sing-box check` does not catch
// (a missing route.final or rule outbound only fails at start, or never).
// It is run on generated configs and on full configs from subscriptions.
func Validate(config []byte) error { return validate(config, nil) }

// validate leaves out what the listed outbounds refer to: a server from a
// subscription may be wrong by itself, which the core's check finds
// (refused.go).
func validate(config []byte, unchecked []string) error {
	var c struct {
		DNS struct {
			Servers []M `json:"servers"`
			Rules   []M `json:"rules"`
			Final   any `json:"final"`
		} `json:"dns"`
		Inbounds  []M `json:"inbounds"`
		Outbounds []M `json:"outbounds"`
		Endpoints []M `json:"endpoints"`
		Route     struct {
			Rules          []M `json:"rules"`
			RuleSet        []M `json:"rule_set"`
			Final          any `json:"final"`
			DomainResolver any `json:"default_domain_resolver"`
		} `json:"route"`
	}
	if err := json.Unmarshal(config, &c); err != nil {
		return i18n.E("the config is not JSON: %w", "конфиг не является JSON: %w", err)
	}

	v := &validator{}
	dnsServer := i18n.T("DNS server", "DNS-сервера")
	outbounds := v.tags("outbounds", c.Outbounds)
	for i, e := range c.Endpoints { // endpoints share the outbound namespace
		if t, _ := e["tag"].(string); t != "" {
			if outbounds[t] {
				v.errorf(i18n.T("endpoints[%d].tag: tag %q is already used", "endpoints[%d].tag: тег %q уже занят"), i, t)
			}
			outbounds[t] = true
		}
	}
	servers := v.tags("dns.servers", c.DNS.Servers)
	ruleSets := v.tags("route.rule_set", c.Route.RuleSet)
	v.tags("inbounds", c.Inbounds)

	ref := func(path string, val any, set map[string]bool, what string) {
		if s, ok := val.(M); ok { // {"server": "x", ...} form of domain_resolver
			val = s["server"]
		}
		if s, _ := val.(string); s != "" && !set[s] {
			v.errorf(i18n.T("%s: no %s tagged %q", "%s: нет %s с тегом %q"), path, what, s)
		}
	}
	for i, o := range c.Outbounds {
		if t, _ := o["tag"].(string); contains(unchecked, t) {
			continue
		}
		p := fmt.Sprintf("outbounds[%d]", i)
		if list, ok := o["outbounds"].([]any); ok {
			for j, t := range list {
				ref(fmt.Sprintf("%s.outbounds[%d]", p, j), t, outbounds, "outbound")
			}
			if len(list) == 0 {
				v.errorf(i18n.T("%s.outbounds: empty list", "%s.outbounds: пустой список"), p)
			}
		}
		ref(p+".default", o["default"], outbounds, "outbound")
		ref(p+".detour", o["detour"], outbounds, "outbound")
		ref(p+".domain_resolver", o["domain_resolver"], servers, dnsServer)
	}
	for i, s := range c.DNS.Servers {
		p := fmt.Sprintf("dns.servers[%d]", i)
		ref(p+".detour", s["detour"], outbounds, "outbound")
		ref(p+".domain_resolver", s["domain_resolver"], servers, dnsServer)
	}
	ref("dns.final", c.DNS.Final, servers, dnsServer)
	walkRules("dns.rules", c.DNS.Rules, func(p string, r M) {
		ref(p+".server", r["server"], servers, dnsServer)
		refList(p+".rule_set", r["rule_set"], func(p string, t any) { ref(p, t, ruleSets, "rule-set") })
	})
	walkRules("route.rules", c.Route.Rules, func(p string, r M) {
		ref(p+".outbound", r["outbound"], outbounds, "outbound")
		refList(p+".rule_set", r["rule_set"], func(p string, t any) { ref(p, t, ruleSets, "rule-set") })
	})
	ref("route.final", c.Route.Final, outbounds, "outbound")
	ref("route.default_domain_resolver", c.Route.DomainResolver, servers, dnsServer)
	for i, rs := range c.Route.RuleSet {
		ref(fmt.Sprintf("route.rule_set[%d].download_detour", i), rs["download_detour"], outbounds, "outbound")
	}
	return v.err()
}

type validator struct{ errs []string }

func (v *validator) errorf(format string, a ...any) {
	v.errs = append(v.errs, fmt.Sprintf(format, a...))
}

func (v *validator) err() error {
	if len(v.errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(v.errs, "; "))
}

func (v *validator) tags(section string, items []M) map[string]bool {
	set := map[string]bool{}
	for i, it := range items {
		t, _ := it["tag"].(string)
		if t == "" {
			continue
		}
		if set[t] {
			v.errorf(i18n.T("%s[%d].tag: duplicate tag %q", "%s[%d].tag: тег %q повторяется"), section, i, t)
		}
		set[t] = true
	}
	return set
}

// walkRules visits rules including nested logical rules.
func walkRules(path string, rules []M, fn func(string, M)) {
	for i, r := range rules {
		p := fmt.Sprintf("%s[%d]", path, i)
		fn(p, r)
		if nested, ok := r["rules"].([]any); ok {
			var sub []M
			for _, n := range nested {
				if m, ok := n.(M); ok {
					sub = append(sub, m)
				}
			}
			walkRules(p+".rules", sub, fn)
		}
	}
}

// refList handles fields that are a string or a list of strings.
func refList(path string, val any, fn func(string, any)) {
	if list, ok := val.([]any); ok {
		for i, t := range list {
			fn(fmt.Sprintf("%s[%d]", path, i), t)
		}
		return
	}
	fn(path, val)
}
