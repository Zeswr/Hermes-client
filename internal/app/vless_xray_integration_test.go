//go:build integration

package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"hermes/internal/config"
	"hermes/internal/core"
)

// ech, pqv and fm of vless:// links against a real Xray server on
// 127.0.0.1, next to a server Xray refuses: the others work all the same.
func TestVLESSParametersThroughXray(t *testing.T) {
	bin, _ := filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	xray := filepath.Join(filepath.Dir(bin), "xray.exe")
	for _, f := range []string{bin, xray} {
		if _, err := os.Stat(f); err != nil {
			t.Skip(err)
		}
	}
	run := func(args ...string) string {
		out, err := exec.Command(xray, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("xray %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	field := func(out, name string) string {
		m := regexp.MustCompile(`(?m)^\s*"?` + name + `"?[^:\n]*:\s*"?([A-Za-z0-9+/=_-]+)`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no %s in\n%s", name, out)
		}
		return m[1]
	}
	const id = "2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e"
	x := run("x25519")
	dsa := run("mldsa65")
	echOut := strings.Fields(run("tls", "ech", "--serverName", "front.example"))
	var b64 []string
	for _, w := range echOut {
		if len(w) > 60 {
			b64 = append(b64, w)
		}
	}
	if len(b64) != 2 {
		t.Fatalf("ech keys: %q", echOut)
	}
	var cert struct{ Certificate, Key []string }
	if err := json.Unmarshal([]byte(run("tls", "cert", "-domain=s.example")), &cert); err != nil {
		t.Fatal(err)
	}
	// what REALITY borrows its handshake from; ML-DSA-65 needs its
	// certificate long: the signature (3309 bytes) takes its place
	target := httptest.NewUnstartedServer(http.NotFoundHandler())
	target.TLS = &tls.Config{Certificates: []tls.Certificate{longCert(t)}}
	target.StartTLS()
	defer target.Close()

	port := func() int {
		p, err := freePort()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	ports := []int{port(), port(), port()}
	in := func(i int, stream map[string]any) map[string]any {
		stream["network"] = "raw"
		return map[string]any{"listen": "127.0.0.1", "port": ports[i], "protocol": "vless", "streamSettings": stream,
			"settings": map[string]any{"decryption": "none", "clients": []any{map[string]any{"id": id}}}}
	}
	certs := map[string]any{"certificates": []any{map[string]any{"certificate": cert.Certificate, "key": cert.Key}}}
	echTLS := map[string]any{"certificates": certs["certificates"], "echServerKeys": b64[1]}
	mask := map[string]any{"tcp": []any{map[string]any{"type": "sudoku", "settings": map[string]any{"password": "pw"}}}}
	cfg, _ := json.Marshal(map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"inbounds": []any{
			in(0, map[string]any{"security": "tls", "tlsSettings": echTLS}),
			in(1, map[string]any{"security": "reality", "realitySettings": map[string]any{"target": target.Listener.Addr().String(),
				"serverNames": []string{"example.com"}, "privateKey": field(x, "Private"), "shortIds": []string{""}, "mldsa65Seed": field(dsa, "Seed")}}),
			in(2, map[string]any{"security": "none", "finalmask": mask}),
		},
		"outbounds": []any{map[string]any{"protocol": "freedom", "settings": map[string]any{"finalRules": []any{map[string]any{"action": "allow"}}}}},
	})
	var ready []string
	for _, p := range ports {
		ready = append(ready, fmt.Sprintf("127.0.0.1:%d", p))
	}
	srv, err := core.StartSidecar(t.Context(), xray, []string{"run", "-config", "stdin:"}, cfg, t.TempDir(), func(l string) { t.Log("server: " + l) }, ready)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	s, err := New(Options{DataDir: t.TempDir(), Binary: bin, DisableTUN: true, MixedPort: 65091, ClashPort: 65092, PingPort: 65093})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	s.Startup(false)
	q := url.QueryEscape
	fm, _ := json.Marshal(mask)
	pin := regexp.MustCompile(`[0-9a-fA-F]{64}`)
	certFile := filepath.Join(t.TempDir(), "c.pem")
	if err := os.WriteFile(certFile, []byte(strings.Join(cert.Certificate, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	pcs := pin.FindString(run("tls", "hash", "--cert", certFile))
	link := func(i int, query, name string) string {
		return fmt.Sprintf("vless://%s@127.0.0.1:%d?%s#%s", id, ports[i], query, name)
	}
	public := field(x, "(?:Password|Public)")
	r, err := s.ImportSubscription(strings.Join([]string{
		link(2, "fm="+q(`{"tcp":[{"type":"fragment","settings":{"packets":"zz"}}]}`), "Bad"),
		link(0, "security=tls&sni=s.example&pcs="+pcs+"&ech="+q(b64[0]), "ECH"),
		link(0, "security=tls&sni=s.example&pcs="+pcs+"&ech="+q("front.example+udp://dns.test:"+echDNS(t, b64[0])), "ECH-DNS"),
		link(1, "security=reality&sni=example.com&pbk="+public+"&pqv="+field(dsa, "Verify"), "PQV"),
		link(2, "fm="+q(string(fm)), "Mask"),
	}, "\n"))
	if err != nil {
		t.Fatal(err)
	}

	// the traffic: without Hermes's binding to the network adapter, which
	// can't reach 127.0.0.1
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "through") }))
	defer web.Close()
	s.mu.Lock()
	nodes := s.p.sub(r.SubID).Result.Nodes
	s.mu.Unlock()
	_, client, err := config.SplitXray(nodes[1:], xray, "pw", false, freePort)
	if err != nil {
		t.Fatal(err)
	}
	client.Hosts = map[string]string{"dns.test": "127.0.0.1"} // as on Android
	if cfg, err = client.Config(); err != nil {
		t.Fatal(err)
	}
	ready = nil
	for _, x := range client.Servers {
		ready = append(ready, fmt.Sprintf("127.0.0.1:%d", x.Port))
	}
	p, err := core.StartSidecar(t.Context(), xray, []string{"run", "-config", "stdin:"}, cfg, t.TempDir(), func(l string) { t.Log("client: " + l) }, ready)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	for i, x := range client.Servers {
		proxy := &url.URL{Scheme: "socks5", User: url.UserPassword(config.XraySocksUser, "pw"), Host: ready[i]}
		c := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
		resp, err := c.Get(web.URL)
		if err != nil {
			t.Errorf("%s: %v", x.Tag, err)
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != "through" {
			t.Errorf("%s: %q", x.Tag, body)
		}
	}

	// Hermes itself starts with the broken one among them
	if err := s.SelectNode(r.SubID, "Mask"); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(); err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(s.Logs(), "\n"))
	}
	for _, n := range s.Status().Subs[0].Nodes {
		if n.Tag != AutoNode && (n.Refused != "") != (n.Tag == "Bad") {
			t.Errorf("%s: refused %q", n.Tag, n.Refused)
		}
	}
	var refused *config.RefusedError
	if err := s.SelectNode(r.SubID, "Bad"); !errors.As(err, &refused) {
		t.Errorf("picked the broken one: %v", err)
	} else {
		t.Log(err)
	}
}

// echDNS answers every question with an HTTPS record holding the ECH config.
func echDNS(t *testing.T, ech string) (port string) {
	conf, err := base64.StdEncoding.DecodeString(ech)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	go func() {
		b := make([]byte, 512)
		for {
			n, from, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			a := append([]byte{b[0], b[1], 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0}, b[12:n]...)
			a = append(a, 0xc0, 12, 0, 65, 0, 1, 0, 0, 0, 60, 0, byte(7+len(conf)), 0, 1, 0, 0, 5, 0, byte(len(conf)))
			_, _ = c.WriteTo(append(a, conf...), from)
		}
	}()
	_, port, _ = net.SplitHostPort(c.LocalAddr().String())
	return port
}

func longCert(t *testing.T) tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"example.com"}}
	for i := range 250 {
		c.DNSNames = append(c.DNSNames, fmt.Sprintf("name-number-%d.example.com", i))
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
