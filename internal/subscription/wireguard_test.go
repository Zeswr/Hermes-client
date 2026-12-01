package subscription

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func key(b byte) string {
	k := make([]byte, 32)
	for i := range k {
		k[i] = b + byte(i)
	}
	return base64.StdEncoding.EncodeToString(k)
}

func endpoint(t *testing.T, n Node) wgEndpoint {
	t.Helper()
	var e wgEndpoint
	if err := json.Unmarshal(n.Outbound, &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// A WireGuard .conf file (WARP from wgcf, AmneziaWG settings added).
func TestParseWireGuardConf(t *testing.T) {
	conf := `[Interface]
PrivateKey = ` + key(1) + `
Address = 172.16.0.2/32, 2606:4700:110:8a36::2/128
DNS = 1.1.1.1
MTU = 1280
Jc = 4
Jmin = 40

[Peer]
PublicKey = ` + key(2) + `
PresharedKey = ` + key(3) + `
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = engage.cloudflareclient.com:2408
PersistentKeepalive = 25 # comment
`
	r, err := Parse([]byte(conf))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Nodes) != 1 || r.Nodes[0].Type != "wireguard" || len(r.Nodes[0].Warnings) != 1 {
		t.Fatalf("%+v", r.Nodes)
	}
	e := endpoint(t, r.Nodes[0])
	p := e.Peers[0]
	if e.PrivateKey != key(1) || e.MTU != 1280 || len(e.Address) != 2 || p.Address != "engage.cloudflareclient.com" ||
		p.Port != 2408 || p.PublicKey != key(2) || p.PreSharedKey != key(3) || p.PersistentKeepaliveInterval != 25 ||
		len(p.AllowedIPs) != 2 || e.Tag != "WireGuard engage.cloudflareclient.com" {
		t.Fatalf("%+v", e)
	}
}

// Share links as v2rayN / NekoBox / Hiddify write them.
func TestParseWireGuardLinks(t *testing.T) {
	links := "wireguard://" + strings.ReplaceAll(key(4), "/", "%2F") + "@162.159.192.1:2408?publicKey=" + key(5) +
		"&address=172.16.0.2%2F32,fd01::2&reserved=1,2,3&mtu=1280#WARP\n" +
		"wg://" + key(6) + "@[2606:4700:d0::a29f:c001]:500?publickey=" + key(7) + "&ip=10.0.0.2\n" +
		"wireguard://notakey@h:1?publickey=" + key(7) + "&address=10.0.0.2/32\n"
	r, err := Parse([]byte(links))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Nodes) != 2 || len(r.Skipped) != 1 {
		t.Fatalf("nodes %+v skipped %+v", r.Nodes, r.Skipped)
	}
	a, b := endpoint(t, r.Nodes[0]), endpoint(t, r.Nodes[1])
	if a.Tag != "WARP" || a.PrivateKey != key(4) || a.Peers[0].PublicKey != key(5) || a.MTU != 1280 ||
		a.Address[1] != "fd01::2/128" || len(a.Peers[0].Reserved) != 3 || a.Peers[0].Port != 2408 {
		t.Fatalf("first %+v", a)
	}
	if b.Peers[0].Address != "2606:4700:d0::a29f:c001" || b.Peers[0].Port != 500 || b.Address[0] != "10.0.0.2/32" {
		t.Fatalf("second %+v", b)
	}
}

// sing-box JSON endpoints: only the safe fields; "system" (a system
// interface) and "listen_port" are dropped.
func TestParseWireGuardJSON(t *testing.T) {
	js := `{"outbounds":[{"type":"direct","tag":"direct"}],"endpoints":[
	  {"type":"wireguard","tag":"wg","system":true,"listen_port":51820,"address":"10.0.0.2/32",
	   "private_key":"` + key(8) + `","peers":[{"address":"1.2.3.4","port":51820,"public_key":"` + key(9) + `","allowed_ips":"0.0.0.0/0"}]},
	  {"type":"tailscale","tag":"ts"}]}`
	r, err := Parse([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Nodes) != 1 || len(r.Skipped) != 1 || r.Nodes[0].Tag != "wg" {
		t.Fatalf("nodes %+v skipped %+v", r.Nodes, r.Skipped)
	}
	raw := string(r.Nodes[0].Outbound)
	if strings.Contains(raw, "system") || strings.Contains(raw, "listen_port") || !strings.Contains(raw, `"allowed_ips":["0.0.0.0/0"]`) {
		t.Fatal(raw)
	}
}
