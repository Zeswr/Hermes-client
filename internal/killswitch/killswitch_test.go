//go:build windows

package killswitch

import (
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/tailscale/wf"
)

// buildRules needs no privileges: check the rule set without installing it.
func TestBuildRules(t *testing.T) {
	exe, _ := os.Executable()
	c := Config{
		CoreExe:    exe,
		TunLocal:   []netip.Prefix{netip.MustParsePrefix("172.19.0.1/30"), netip.MustParsePrefix("fdfe:dcba:9876::1/126")},
		DirectApps: []string{exe, `C:\definitely\missing\app.exe`},
		DirectNets: []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")},
	}
	rules, err := buildRules(c)
	if err != nil {
		t.Fatal(err)
	}
	var blocks, forwards, allowsV4, allowsV6 int
	names := map[string]bool{}
	for _, r := range rules {
		names[r.Name] = true
		if r.Sublayer != sublayerID || r.Provider != providerID {
			t.Errorf("%s: wrong sublayer/provider", r.Name)
		}
		switch r.Action {
		case wf.ActionBlock:
			if r.Layer == wf.LayerIPForwardV4 || r.Layer == wf.LayerIPForwardV6 {
				forwards++
				if len(r.Conditions) != 1 || r.Conditions[0].Field != wf.FieldIPSourceAddress {
					t.Errorf("%s must match only the tunnel's own addresses", r.Name)
				}
				continue
			}
			blocks++
			if len(r.Conditions) != 0 || r.Weight >= weightAllow {
				t.Errorf("block rule %s must be unconditional and outweighed", r.Name)
			}
		case wf.ActionPermit:
			if strings.HasSuffix(r.Name, "v4") {
				allowsV4++
			} else {
				allowsV6++
			}
		}
	}
	if blocks != 2 {
		t.Errorf("want one block rule per family, got %d", blocks)
	}
	if forwards != 2 {
		t.Errorf("want one forward rule per tunnel address, got %d", forwards)
	}
	for _, want := range []string{
		"Hermes allow loopback v4", "Hermes allow LAN 192.168.0.0/16 v4", "Hermes allow LAN fe80::/10 v6",
		"Hermes allow tunnel 172.19.0.1/30 v4", "Hermes allow tunnel fdfe:dcba:9876::1/126 v6",
		"Hermes allow direct 203.0.113.0/24 v4",
	} {
		if !names[want] {
			t.Errorf("missing rule %q", want)
		}
	}
	if names["Hermes allow direct 203.0.113.0/24 v6"] {
		t.Error("v4 prefix added to the v6 layer")
	}
	// loopback + 6 LAN v4 + tunnel + core + existing direct app + direct net
	if allowsV4 != 1+6+1+2+1 {
		t.Errorf("v4 allow rules: %d", allowsV4)
	}

	// test scope: blocks only the given prefixes
	c.Scope = []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")}
	rules, _ = buildRules(c)
	for _, r := range rules {
		if r.Action == wf.ActionBlock && len(r.Conditions) != 1 {
			t.Errorf("scoped block without condition: %s", r.Name)
		}
	}

	c.CoreExe = `C:\missing\sing-box.exe`
	if _, err := buildRules(c); err == nil {
		t.Error("missing core accepted")
	}
}
