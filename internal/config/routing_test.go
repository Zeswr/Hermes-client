package config

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestValidateRouting(t *testing.T) {
	ok := []RouteRule{
		{Action: ActionDirect, Domains: []string{"example.com", "full:a.b.com", "keyword:google", `regexp:^ads\.`, "geosite:category-ru"}},
		{Action: ActionProxy, IPs: []string{"1.2.3.4", "10.0.0.0/8", "2001:db8::/32", "2001:0db8:0000:0000:0000:0000:0000:0001", "geoip:ru"}},
		{Action: ActionBlock, Ports: []string{"443", "6881-6889"}, Network: "udp"},
		{Action: ActionDirect, Processes: []string{"telegram.exe", `C:\Apps\x.exe`}, Protocols: []string{"bittorrent"}},
	}
	for _, r := range ok {
		r.Enabled = true
		if err := ValidateRouting(Routing{Rules: []RouteRule{r}}); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	bad := map[string]RouteRule{
		"ни одного условия":     {Action: ActionDirect},
		"неизвестное действие":  {Action: "drop", Ports: []string{"1"}},
		"неизвестный префикс":   {Action: ActionDirect, Domains: []string{"geoip:ru"}},
		"регулярное выражение":  {Action: ActionDirect, Domains: []string{"regexp:(("}},
		"неверный домен":        {Action: ActionDirect, Domains: []string{"a b.com"}},
		"неверный IP":           {Action: ActionDirect, IPs: []string{"300.1.1.1"}},
		"неверное имя списка":   {Action: ActionDirect, IPs: []string{"geoip:RU!"}},
		"неверный порт":         {Action: ActionDirect, Ports: []string{"70000"}},
		"неверный порт \"9-1\"": {Action: ActionDirect, Ports: []string{"9-1"}},
		"неизвестный протокол":  {Action: ActionDirect, Protocols: []string{"smtp"}},
		"неизвестная сеть":      {Action: ActionDirect, Network: "icmp"},
		"не полный путь":        {Action: ActionDirect, Processes: []string{`Games\`}},
	}
	for want, r := range bad {
		r.Name = "x"
		err := ValidateRouting(Routing{Rules: []RouteRule{r}})
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "«x»") {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

func TestCompileRule(t *testing.T) {
	all := func(string) bool { return true }
	r := RouteRule{Action: ActionDirect, Enabled: true,
		Domains:   []string{"example.com", "full:a.b.com", "keyword:google", `regexp:^ads\.`, "geosite:category-ru"},
		IPs:       []string{"1.2.3.4", "10.0.0.0/8", "geoip:ru"},
		Ports:     []string{"443", "6881-6889"},
		Processes: []string{"telegram.exe", `C:\Apps\x.exe`, `D:\Games\`},
		Protocols: []string{"bittorrent"},
		Network:   "udp",
	}
	c, ok := compileRule(r, all, nil)
	if !ok {
		t.Fatal("rule dropped")
	}
	got, _ := json.Marshal(c.route)
	want := `{"domain":["a.b.com"],"domain_keyword":["google"],"domain_regex":["^ads\\."],"domain_suffix":["example.com"],` +
		`"ip_cidr":["1.2.3.4/32","10.0.0.0/8"],"network":"udp","outbound":"direct","port":[443],"port_range":["6881:6889"],` +
		`"process_path_regex":["(?i)(^|[\\\\/])telegram\\.exe$","(?i)^C:[\\\\/]Apps[\\\\/]x\\.exe$","(?i)^D:[\\\\/]Games[\\\\/]"],"protocol":["bittorrent"],` +
		`"rule_set":["geosite-category-ru","geoip-ru"]}`
	if string(got) != want {
		t.Errorf("route rule\n got %s\nwant %s", got, want)
	}
	if c.dns != nil {
		t.Errorf("rule with ports/processes must not affect DNS: %v", c.dns)
	}
	// names, paths and folders in one list (sing-box ORs within a field but
	// ANDs process_name with process_path_regex), any case, either slash
	procs, _ := c.route["process_path_regex"].([]string)
	match := func(path string) bool {
		for _, p := range procs {
			if regexp.MustCompile(p).MatchString(path) {
				return true
			}
		}
		return false
	}
	for path, want := range map[string]bool{
		`C:\Program Files\Telegram\Telegram.exe`: true,
		`C:\Apps\x.exe`:                          true,
		`c:/apps/X.EXE`:                          true,
		`C:\Apps\x.exe.bak`:                      false,
		`D:\Games\Albion\game\Albion-Online.exe`: true,
		`d:\games\a.exe`:                         true,
		`D:\GamesOther\a.exe`:                    false,
		`C:\x\notelegram.exe`:                    false,
	} {
		if match(path) != want {
			t.Errorf("%s: match %v, want %v (%q)", path, !want, want, procs)
		}
	}

	// domain-only direct rule feeds local DNS (geosite yes, geoip never)
	c, _ = compileRule(RouteRule{Action: ActionDirect, Domains: []string{"ya.ru", "geosite:category-ru"}}, all, nil)
	if !reflect.DeepEqual(c.dns, M{"domain_suffix": []string{"ya.ru"}, "rule_set": []string{"geosite-category-ru"}}) {
		t.Errorf("dns %v", c.dns)
	}
	c, _ = compileRule(RouteRule{Action: ActionProxy, Domains: []string{"x.com"}}, all, nil)
	if c.outbound != "proxy-out" || c.dns == nil {
		t.Errorf("proxy rule: %v %v", c.outbound, c.dns)
	}
	c, _ = compileRule(RouteRule{Action: ActionBlock, Domains: []string{"ads.com"}}, all, nil)
	if c.route["action"] != "reject" || c.route["outbound"] != nil || c.dns != nil {
		t.Errorf("block: %v", c.route)
	}

	// a server rule: its outbound; blocked while the server is gone
	de := &ServerRef{Sub: "s1", Tag: "Germany"}
	server := func(r ServerRef) string {
		if r == *de {
			return "Germany 2"
		}
		return ""
	}
	c, _ = compileRule(RouteRule{Action: ActionServer, Server: de, Domains: []string{"x.com"}}, all, server)
	if c.route["outbound"] != "Germany 2" || c.outbound != "Germany 2" || c.dns == nil {
		t.Errorf("server: %v", c.route)
	}
	c, _ = compileRule(RouteRule{Action: ActionServer, Server: &ServerRef{Sub: "s1", Tag: "Gone"}, Domains: []string{"x.com"}}, all, server)
	if c.route["action"] != "reject" || c.route["outbound"] != nil || c.dns != nil {
		t.Errorf("gone server: %v", c.route)
	}
	if validateRule(RouteRule{Action: ActionServer, Domains: []string{"x.com"}}) == nil {
		t.Error("server rule without a server accepted")
	}

	// missing rule-sets: drop only the list, or the whole rule if nothing is left
	none := func(string) bool { return false }
	if _, ok := compileRule(RouteRule{Action: ActionDirect, Domains: []string{"geosite:category-ru"}}, none, nil); ok {
		t.Error("rule with only a missing list must be dropped (it would match everything)")
	}
	c, ok = compileRule(RouteRule{Action: ActionDirect, Domains: []string{"geosite:category-ru", "ya.ru"}}, none, nil)
	if !ok || c.route["rule_set"] != nil || c.route["domain_suffix"] == nil {
		t.Errorf("partial rule: %v %v", ok, c.route)
	}
	if _, ok := compileRule(RouteRule{Action: ActionDirect, Ports: []string{"22"}}, none, nil); !ok {
		t.Error("rule without lists must stay")
	}
}

func TestRoutingDisabledAndRuleSets(t *testing.T) {
	r := DefaultRouting()
	tags := []string{}
	for _, rs := range r.RuleSets() {
		tags = append(tags, rs.Tag)
	}
	if strings.Join(tags, ",") != "geosite-category-ru,geoip-ru" {
		t.Errorf("rule sets %v (disabled ads rule must not be listed)", tags)
	}
	r.Enabled = false
	if len(r.RuleSets()) != 0 {
		t.Error("disabled routing needs no rule-sets")
	}
	s := testSettings(false)
	rules, dns, sets := compileRouting(s)
	if rules != nil || dns != nil || sets != nil {
		t.Error("disabled routing must add nothing")
	}
}
