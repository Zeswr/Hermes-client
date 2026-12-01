package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestShareRoundTrip(t *testing.T) {
	p := Profile{ID: "x", Name: "Games", RemoteDNSForAll: true, Rules: []RouteRule{
		{Name: "Steam", Enabled: true, Action: ActionDirect, Processes: []string{"steam.exe", `D:\Games\`}},
		{Name: "Game", Enabled: true, Action: ActionDirect, Processes: []string{`D:\Apps\game.exe`}},
		{Name: "RU", Enabled: false, Action: ActionDirect, Domains: []string{"geosite:category-ru"}},
	}}
	if !HasPaths(p) {
		t.Fatal("paths not seen")
	}
	data, err := ExportProfiles([]Profile{p}, false)
	if err != nil {
		t.Fatal(err)
	}
	im, err := ParseProfiles(data)
	if err != nil {
		t.Fatal(err)
	}
	want := p
	want.ID = ""
	if len(im.Profiles) != 1 || !reflect.DeepEqual(im.Profiles[0], want) {
		t.Fatalf("round trip:\n%+v\n%+v", im.Profiles, want)
	}

	data, _ = ExportProfiles([]Profile{p}, true)
	im, err = ParseProfiles(data)
	if err != nil {
		t.Fatal(err)
	}
	rules := im.Profiles[0].Rules
	// the rule with only a path is gone; the other keeps the name
	if len(rules) != 2 || !reflect.DeepEqual(rules[0].Processes, []string{"steam.exe"}) || strings.Contains(string(data), `Games\\`) {
		t.Fatalf("without paths: %+v\n%s", rules, data)
	}
}

// Rules as v2rayN exports them to the clipboard.
func TestImportV2RayNRules(t *testing.T) {
	data := `[
	  {"id":"1","outboundTag":"direct","domain":["geosite:category-ru","domain:yandex.ru","full:vk.com","regexp:^ads\\.","google","ext:custom.dat:x"],"enabled":true,"remarks":"RU sites"},
	  {"outboundTag":"direct","ip":["geoip:private","geoip:RU","10.0.0.0/8"],"remarks":"RU IPs"},
	  {"outboundTag":"block","protocol":["bittorrent"],"port":"6881-6889,51413"},
	  {"outboundTag":"direct","ip":["geoip:private"],"remarks":"LAN"},
	  {"outboundTag":"proxy","process":["Telegram.exe","C:\\Apps\\x.exe","relative\\y.exe"],"network":"tcp,udp","enabled":false},
	  {"inboundTag":["api"],"outboundTag":"api"},
	  {"outboundTag":"proxy","port":"0-65535"}
	]`
	im, err := ParseProfiles([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(im.Profiles) != 1 || im.Profiles[0].Name != "v2rayN" {
		t.Fatalf("%+v", im.Profiles)
	}
	got := im.Profiles[0].Rules
	want := []RouteRule{
		{Name: "RU sites", Enabled: true, Action: ActionDirect, Domains: []string{"geosite:category-ru", "yandex.ru", "full:vk.com", `regexp:^ads\.`, "keyword:google"}},
		{Name: "RU IPs", Enabled: true, Action: ActionDirect, IPs: []string{"geoip:ru", "10.0.0.0/8"}},
		{Name: "Правило 3", Enabled: true, Action: ActionBlock, Ports: []string{"6881-6889", "51413"}, Protocols: []string{"bittorrent"}},
		{Name: "Правило 5", Enabled: false, Action: ActionProxy, Processes: []string{"Telegram.exe", `C:\Apps\x.exe`}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rules:\n%+v\nwant\n%+v", got, want)
	}
	notes := strings.Join(im.Skipped, "\n")
	for _, s := range []string{"ext:custom.dat:x", "LAN", "локальные", "relative", "inbound", "0-65535"} {
		if !strings.Contains(notes, s) {
			t.Errorf("no note about %q in:\n%s", s, notes)
		}
	}
}

// A v2rayN routing item keeps its rules as a JSON string; templates hold
// several items. Xray configs have routing.rules.
func TestImportRoutingItemsAndXray(t *testing.T) {
	item := `{"remarks":"RU direct","ruleSet":"[{\"outboundTag\":\"direct\",\"domain\":[\"geosite:category-ru\"]}]"}`
	im, err := ParseProfiles([]byte(`{"version":1,"routingItems":[` + item + `,{"Remarks":"Ads","RuleSet":[{"OutboundTag":"block","Domain":["geosite:category-ads-all"]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(im.Profiles) != 2 || im.Profiles[0].Name != "RU direct" || im.Profiles[1].Name != "Ads" ||
		im.Profiles[1].Rules[0].Action != ActionBlock {
		t.Fatalf("%+v", im.Profiles)
	}
	im, err = ParseProfiles([]byte(`{"routing":{"domainStrategy":"IPIfNonMatch","rules":[{"type":"field","outboundTag":"direct","port":443}]}}`))
	if err != nil || len(im.Profiles) != 1 || im.Profiles[0].Name != "Xray" || im.Profiles[0].Rules[0].Ports[0] != "443" {
		t.Fatalf("xray: %+v %v", im, err)
	}
	for _, bad := range []string{"hello", `{"format":"hermes-routing","version":9,"profiles":[]}`, `[]`, `{"a":1}`} {
		if _, err := ParseProfiles([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// Users of runetfreedom's geosite.dat in v2rayN write its own lists as
// geosite:/geoip:; they exist only there.
func TestImportRunetfreedomLists(t *testing.T) {
	im, err := ParseProfiles([]byte(`[{"outboundTag":"proxy","domain":["geosite:ru-blocked","geosite:youtube"],"ip":["geoip:ru-blocked"]}]`))
	if err != nil {
		t.Fatal(err)
	}
	r := im.Profiles[0].Rules[0]
	if !reflect.DeepEqual(r.Domains, []string{"rf-geosite:ru-blocked", "geosite:youtube"}) || !reflect.DeepEqual(r.IPs, []string{"rf-geoip:ru-blocked"}) {
		t.Fatalf("%+v", r)
	}
	sets := Profile{Rules: []RouteRule{r}}.Routing().RuleSets()
	if len(sets) != 3 || sets[0].Tag != "rf-geosite-ru-blocked" ||
		sets[0].URL != "https://raw.githubusercontent.com/runetfreedom/russia-v2ray-rules-dat/release/sing-box/rule-set-geosite/geosite-ru-blocked.srs" ||
		sets[2].URL != "https://raw.githubusercontent.com/runetfreedom/russia-v2ray-rules-dat/release/sing-box/rule-set-geoip/geoip-ru-blocked.srs" {
		t.Fatalf("%+v", sets)
	}
	if err := validateRule(RouteRule{Action: ActionProxy, Domains: []string{"rf-geoip:ru"}}); err == nil {
		t.Error("rf-geoip accepted as a domain list")
	}
}
