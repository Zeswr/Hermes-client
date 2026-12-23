package killswitch

import (
	"errors"
	"fmt"
	"net/netip"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

var (
	providerID = wf.ProviderID(windows.GUID{Data1: 0x6a3f1c2e, Data2: 0x9b41, Data3: 0x4d7a, Data4: [8]byte{0x8e, 0x52, 0x1f, 0x0c, 0x7d, 0x3a, 0x44, 0x91}})
	sublayerID = wf.SublayerID(windows.GUID{Data1: 0x6a3f1c2e, Data2: 0x9b41, Data3: 0x4d7a, Data4: [8]byte{0x8e, 0x52, 0x1f, 0x0c, 0x7d, 0x3a, 0x44, 0x92}})
)

const (
	weightAllow = 10
	weightBlock = 1
)

func session() (*wf.Session, error) {
	s, err := wf.New(&wf.Options{
		Name:        "Hermes kill switch",
		Description: "Blocks traffic outside the Hermes tunnel",
		Dynamic:     false, // rules must outlive the process
	})
	if err != nil {
		return nil, fmt.Errorf("WFP: %w", err)
	}
	return s, nil
}

// Enable installs (or replaces) the rules. New rules are added before the old
// ones are removed, so a reconnect never leaves a gap.
func Enable(c Config) error {
	s, err := session()
	if err != nil {
		return err
	}
	defer s.Close()
	if err := ensureContainer(s); err != nil {
		return err
	}
	old, err := ourRules(s)
	if err != nil {
		return err
	}
	rules, err := buildRules(c)
	if err != nil {
		return err
	}
	for _, r := range rules {
		if r.ID, err = newRuleID(); err != nil {
			return err
		}
		if err := s.AddRule(r); err != nil {
			// leave the old rules in place: a partial set could leak
			for _, done := range rules {
				if done == r {
					break
				}
				_ = s.DeleteRule(done.ID)
			}
			return fmt.Errorf("WFP rule %q: %w", r.Name, err)
		}
	}
	for _, id := range old {
		if err := s.DeleteRule(id); err != nil {
			return err
		}
	}
	return nil
}

// Disable removes all Hermes rules.
func Disable() error {
	s, err := session()
	if err != nil {
		return err
	}
	defer s.Close()
	ids, err := ourRules(s)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.DeleteRule(id); err != nil {
			return err
		}
	}
	if err := s.DeleteSublayer(sublayerID); err != nil && !notFound(err) {
		return err
	}
	if err := s.DeleteProvider(providerID); err != nil && !notFound(err) {
		return err
	}
	return nil
}

// Enabled reports whether Hermes rules are installed.
func Enabled() (bool, error) {
	s, err := session()
	if err != nil {
		return false, err
	}
	defer s.Close()
	ids, err := ourRules(s)
	return len(ids) > 0, err
}

func ensureContainer(s *wf.Session) error {
	err := s.AddProvider(&wf.Provider{ID: providerID, Name: "Hermes", Description: "Hermes proxy client"})
	if err != nil && !exists(err) {
		return err
	}
	err = s.AddSublayer(&wf.Sublayer{ID: sublayerID, Name: "Hermes kill switch", Provider: providerID, Weight: 0x8000})
	if err != nil && !exists(err) {
		return err
	}
	return nil
}

func ourRules(s *wf.Session) ([]wf.RuleID, error) {
	rules, err := s.Rules()
	if err != nil {
		return nil, err
	}
	var ids []wf.RuleID
	for _, r := range rules {
		if r.Sublayer == sublayerID {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

func newRuleID() (wf.RuleID, error) {
	g, err := windows.GenerateGUID()
	return wf.RuleID(g), err
}

// WFP error codes.
const (
	errProviderNF    windows.Errno = 0x80320005 // FWP_E_PROVIDER_NOT_FOUND
	errSublayerNF    windows.Errno = 0x80320007 // FWP_E_SUBLAYER_NOT_FOUND
	errNotFound      windows.Errno = 0x80320008 // FWP_E_NOT_FOUND
	errAlreadyExists windows.Errno = 0x80320009 // FWP_E_ALREADY_EXISTS
)

func exists(err error) bool { return errors.Is(err, errAlreadyExists) }

func notFound(err error) bool {
	return errors.Is(err, errNotFound) || errors.Is(err, errSublayerNF) || errors.Is(err, errProviderNF)
}

// buildRules turns the config into WFP rules for both address families.
// Allow rules outweigh the block rule inside our sublayer.
func buildRules(c Config) ([]*wf.Rule, error) {
	var appIDs []string
	for _, p := range append([]string{c.CoreExe}, c.DirectApps...) {
		if p == "" {
			continue
		}
		id, err := wf.AppID(p)
		if err != nil {
			if p == c.CoreExe {
				return nil, fmt.Errorf("app id of %s: %w", p, err)
			}
			continue // a direct-rule app that isn't installed: nothing to allow
		}
		appIDs = append(appIDs, id)
	}

	var rules []*wf.Rule
	for _, fam := range []struct {
		name    string
		layer   wf.LayerID
		forward wf.LayerID
		v6      bool
	}{{"v4", wf.LayerALEAuthConnectV4, wf.LayerIPForwardV4, false}, {"v6", wf.LayerALEAuthConnectV6, wf.LayerIPForwardV6, true}} {
		allow := func(name string, m *wf.Match) {
			rules = append(rules, &wf.Rule{
				Name: "Hermes allow " + name + " " + fam.name, Layer: fam.layer, Sublayer: sublayerID,
				Provider: providerID, Weight: weightAllow, Action: wf.ActionPermit, Conditions: []*wf.Match{m},
			})
		}
		prefixes := func(ps []netip.Prefix) []netip.Prefix {
			var out []netip.Prefix
			for _, p := range ps {
				if p.Addr().Is6() == fam.v6 {
					out = append(out, p)
				}
			}
			return out
		}

		allow("loopback", &wf.Match{Field: wf.FieldFlags, Op: wf.MatchTypeFlagsAllSet, Value: wf.ConditionFlagIsLoopback})
		for _, p := range prefixes(LAN) {
			allow("LAN "+p.String(), &wf.Match{Field: wf.FieldIPRemoteAddress, Op: wf.MatchTypeEqual, Value: p})
		}
		for _, p := range prefixes(c.TunLocal) {
			allow("tunnel "+p.String(), &wf.Match{Field: wf.FieldIPLocalAddress, Op: wf.MatchTypeEqual, Value: p})
		}
		// sing-box turns IP forwarding on for the TUN adapter, and Windows
		// then forwards the last SYN of a connection the tunnel leaves
		// unanswered (a hung core) to the physical adapter. The connection
		// was allowed above, forwarded packets pass only this layer.
		for _, p := range prefixes(c.TunLocal) {
			rules = append(rules, &wf.Rule{
				Name: "Hermes block forwarded from tunnel " + p.String() + " " + fam.name, Layer: fam.forward, Sublayer: sublayerID,
				Provider: providerID, Weight: weightBlock, Action: wf.ActionBlock,
				Conditions: []*wf.Match{{Field: wf.FieldIPSourceAddress, Op: wf.MatchTypeEqual, Value: p}},
			})
		}
		for _, id := range appIDs {
			allow("app", &wf.Match{Field: wf.FieldALEAppID, Op: wf.MatchTypeEqual, Value: id})
		}
		for _, p := range prefixes(c.DirectNets) {
			allow("direct "+p.String(), &wf.Match{Field: wf.FieldIPRemoteAddress, Op: wf.MatchTypeEqual, Value: p})
		}

		block := func(conds []*wf.Match, what string) {
			rules = append(rules, &wf.Rule{
				Name: "Hermes block " + what + " " + fam.name, Layer: fam.layer, Sublayer: sublayerID,
				Provider: providerID, Weight: weightBlock, Action: wf.ActionBlock, Conditions: conds,
			})
		}
		if len(c.Scope) == 0 {
			block(nil, "all")
		} else {
			for _, p := range prefixes(c.Scope) {
				block([]*wf.Match{{Field: wf.FieldIPRemoteAddress, Op: wf.MatchTypeEqual, Value: p}}, p.String())
			}
		}
	}
	return rules, nil
}
