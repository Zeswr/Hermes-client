package mobile

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"hermes/internal/config"
	"hermes/internal/i18n"

	"rsc.io/qr"
)

// Typing a link with a remote is hopeless, so while the "Add" screen is
// open the TV serves a small page in the home network: a phone scans the
// QR code (or a computer opens the address) and pastes the link there.
// The page is reachable only with a one-time token in its path and only
// until the screen closes.

var (
	shareMu  sync.Mutex
	shareSrv *http.Server
	shareURL string
)

// ShareStart starts the page on the TV's address ip and returns its URL.
func ShareStart(ip string) (string, error) {
	shareMu.Lock()
	defer shareMu.Unlock()
	if shareSrv != nil {
		return shareURL, nil
	}
	if net.ParseIP(ip) == nil {
		return "", errors.New(i18n.T("no address in the home network", "нет адреса в домашней сети"))
	}
	l, err := net.Listen("tcp4", net.JoinHostPort(ip, "8765"))
	if err != nil {
		if l, err = net.Listen("tcp4", net.JoinHostPort(ip, "0")); err != nil {
			return "", err
		}
	}
	token := config.RandomSecret(6)
	mux := http.NewServeMux()
	mux.HandleFunc("/"+token, sharePage)
	shareSrv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	shareURL = fmt.Sprintf("http://%s/%s", l.Addr().String(), token)
	if cert, err := selfSigned(ip); err == nil {
		l = &eitherListener{Listener: l, tls: &tls.Config{Certificates: []tls.Certificate{cert}}}
	}
	go shareSrv.Serve(l)
	return shareURL, nil
}

// Browsers try https:// first even for an address in the home network
// (Chrome's HTTPS-Upgrades) and some don't fall back to http://. The port
// answers both: TLS with a certificate the TV signs itself (the browser
// warns once, "proceed" opens the page; no one issues one for a home
// address), plain HTTP otherwise.
type eitherListener struct {
	net.Listener
	tls *tls.Config
}

func (l *eitherListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &sniffConn{Conn: c, cfg: l.tls}, nil
}

// sniffConn turns into a TLS server conn if its first byte is a TLS
// handshake record (0x16); decided on the first Read, off Accept's loop.
type sniffConn struct {
	net.Conn
	cfg  *tls.Config
	once sync.Once
	r    io.Reader
	err  error
	tc   *tls.Conn
}

func (c *sniffConn) init() {
	_ = c.Conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	b := bufio.NewReader(c.Conn)
	first, err := b.Peek(1)
	_ = c.Conn.SetReadDeadline(time.Time{})
	if err != nil {
		c.err = err
		return
	}
	pc := &peekedConn{Conn: c.Conn, r: b}
	if first[0] == 0x16 {
		c.tc = tls.Server(pc, c.cfg)
		c.r = c.tc
		return
	}
	c.r = pc
}

func (c *sniffConn) Read(p []byte) (int, error) {
	c.once.Do(c.init)
	if c.err != nil {
		return 0, c.err
	}
	return c.r.Read(p)
}

func (c *sniffConn) Write(p []byte) (int, error) {
	c.once.Do(c.init)
	if c.tc != nil {
		return c.tc.Write(p)
	}
	return c.Conn.Write(p)
}

func (c *sniffConn) Close() error {
	if c.tc != nil {
		return c.tc.Close()
	}
	return c.Conn.Close()
}

type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// selfSigned is a certificate for the TV's address, made at each start.
func selfSigned(ip string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "Hermes TV"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP(ip)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// ShareStop closes the page.
func ShareStop() {
	shareMu.Lock()
	defer shareMu.Unlock()
	if shareSrv != nil {
		_ = shareSrv.Close()
		shareSrv, shareURL = nil, ""
	}
}

// QR returns the text as a QR code PNG.
func QR(text string) ([]byte, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	c.Scale = 8
	return c.PNG(), nil
}

func sharePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	msg, bad := "", false
	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 256<<10))
		link := strings.TrimSpace(formValue(string(body)))
		if err := AddSubscription(link); err != nil {
			msg, bad = i18n.T("Error: ", "Ошибка: ")+err.Error(), true
		} else {
			msg = i18n.T("Done: added to the TV.", "Готово — подписка добавлена на телевизор.")
		}
	}
	cls := "ok"
	if bad {
		cls = "bad"
	}
	page := pageHTML
	if i18n.Lang() == "en" {
		page = pageHTMLEn
	}
	fmt.Fprintf(w, page, cls, html.EscapeString(msg))
}

// formValue reads "link=..." from a urlencoded form without net/url's
// limits on odd characters in share links.
func formValue(body string) string {
	for _, part := range strings.Split(body, "&") {
		if v, ok := strings.CutPrefix(part, "link="); ok {
			if s, err := unescape(v); err == nil {
				return s
			}
		}
	}
	return ""
}

func unescape(s string) (string, error) {
	s = strings.ReplaceAll(s, "+", " ")
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			var c byte
			if _, err := fmt.Sscanf(s[i+1:i+3], "%02x", &c); err != nil {
				return "", err
			}
			b.WriteByte(c)
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String(), nil
}

const pageHTML = `<!doctype html>
<html lang="ru"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Hermes — добавить подписку</title>
<style>
body{margin:0;padding:24px 16px;background:#070707;color:#eee;font:16px/1.5 system-ui,sans-serif}
main{max-width:560px;margin:0 auto}
h1{font-size:22px;margin:0 0 6px}p{color:#9a9a9a;margin:0 0 16px}
textarea{width:100%%;box-sizing:border-box;min-height:120px;padding:12px;border-radius:10px;border:1px solid #333;background:#111;color:#eee;font:14px monospace}
button{margin-top:12px;width:100%%;padding:14px;border:0;border-radius:10px;background:#f7931a;color:#000;font-size:17px;font-weight:600}
.ok{color:#7ecf6a}.bad{color:#e5604d}
</style></head><body><main>
<h1>Hermes на телевизоре</h1>
<p>Вставьте ссылку на подписку (https://…) или на сервер (vless://, hy2://, ss://, trojan://, vmess://, tuic://, socks://, wireguard://…). Можно несколько строк.</p>
<form method="post">
<textarea name="link" autofocus placeholder="https://…"></textarea>
<button type="submit">Добавить на телевизор</button>
</form>
<p class="%s" style="margin-top:16px">%s</p>
</main></body></html>`

const pageHTMLEn = `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Hermes: add a subscription</title>
<style>
body{margin:0;padding:24px 16px;background:#070707;color:#eee;font:16px/1.5 system-ui,sans-serif}
main{max-width:560px;margin:0 auto}
h1{font-size:22px;margin:0 0 6px}p{color:#9a9a9a;margin:0 0 16px}
textarea{width:100%%;box-sizing:border-box;min-height:120px;padding:12px;border-radius:10px;border:1px solid #333;background:#111;color:#eee;font:14px monospace}
button{margin-top:12px;width:100%%;padding:14px;border:0;border-radius:10px;background:#f7931a;color:#000;font-size:17px;font-weight:600}
.ok{color:#7ecf6a}.bad{color:#e5604d}
</style></head><body><main>
<h1>Hermes on the TV</h1>
<p>Paste a subscription link (https://…) or a server link (vless://, hy2://, ss://, trojan://, vmess://, tuic://, socks://, wireguard://…). Several lines are fine.</p>
<form method="post">
<textarea name="link" autofocus placeholder="https://…"></textarea>
<button type="submit">Add to the TV</button>
</form>
<p class="%s" style="margin-top:16px">%s</p>
</main></body></html>`
