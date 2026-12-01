package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateReference(t *testing.T) {
	ref, err := os.ReadFile(filepath.Join("..", "..", "reference", "config.json"))
	if err != nil {
		t.Skip("no reference config")
	}
	if err := Validate(ref); err != nil {
		t.Fatal(err)
	}
}

// Each case is an error `sing-box check` 1.14.1 lets through.
func TestValidateCatches(t *testing.T) {
	base := `{
	  "dns": {"servers": [{"tag": "d", "type": "local"}], "final": "d", "rules": [@DNSRULES@]},
	  "outbounds": [
	    {"type": "selector", "tag": "sel", "outbounds": [@SEL@]},
	    {"type": "direct", "tag": "direct"}
	  ],
	  "route": {"final": @FINAL@, "rules": [@RULES@], "rule_set": [@RS@]}
	}`
	ok := map[string]string{"@DNSRULES@": "", "@SEL@": `"direct"`, "@FINAL@": `"sel"`, "@RULES@": "", "@RS@": ""}
	build := func(over map[string]string) string {
		s := base
		for k, v := range ok {
			if o, has := over[k]; has {
				v = o
			}
			s = strings.Replace(s, k, v, 1)
		}
		return s
	}
	if err := Validate([]byte(build(nil))); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	cases := []struct {
		over map[string]string
		want string
	}{
		{map[string]string{"@FINAL@": `"nope"`}, `route.final: нет outbound с тегом "nope"`},
		{map[string]string{"@RULES@": `{"outbound": "ghost"}`}, `route.rules[0].outbound: нет outbound с тегом "ghost"`},
		{map[string]string{"@RULES@": `{"type": "logical", "mode": "or", "rules": [{"port": 1}, {"rule_set": ["x"]}], "outbound": "direct"}`},
			`route.rules[0].rules[1].rule_set[0]: нет rule-set с тегом "x"`},
		{map[string]string{"@SEL@": `"direct", "missing"`}, `outbounds[0].outbounds[1]: нет outbound с тегом "missing"`},
		{map[string]string{"@SEL@": ``}, `outbounds[0].outbounds: пустой список`},
		{map[string]string{"@DNSRULES@": `{"server": "remote"}`}, `dns.rules[0].server: нет DNS-сервера с тегом "remote"`},
		{map[string]string{"@RS@": `{"tag": "r", "type": "remote", "url": "u", "download_detour": "proxy-out"}`},
			`route.rule_set[0].download_detour: нет outbound с тегом "proxy-out"`},
	}
	for _, c := range cases {
		err := Validate([]byte(build(c.over)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want %q", c.over, err, c.want)
		}
	}
	if err := Validate([]byte(`{"outbounds": [{"type": "direct", "tag": "a"}, {"type": "direct", "tag": "a"}]}`)); err == nil {
		t.Error("duplicate tag not caught")
	}
}
