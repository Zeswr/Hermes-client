package subscription

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestMessage(t *testing.T) {
	b64 := func(s string) string { return "base64:" + base64.StdEncoding.EncodeToString([]byte(s)) }
	for in, want := range map[string]string{
		"": "", "  ": "", "base64:???": "",
		"Hello": "Hello",
		b64("Привет 👨‍👩‍👧\r\nновый сервер\n\n\n\nв DE "): "Привет 👨‍👩‍👧\nновый сервер\n\nв DE",
		b64("a\u202eb\x00\x1bc\ufeff"): "abc",
		b64("<b>x</b>"):                "<b>x</b>",
		"bad \xff byte":                "bad  byte",
		b64(strings.Repeat("я", 600)):  strings.Repeat("я", 500) + "…",
	} {
		if got := message(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestMessageLinks(t *testing.T) {
	for _, c := range []struct {
		msg, more string
		want      []string
	}{
		{"no links", "", nil},
		{"see https://a.com/x.", "", []string{"https://a.com/x"}},
		{"(https://a.com), «https://b.com/я»; http://c.com tg://x https://a.com", "", []string{"https://a.com", "https://b.com/я"}},
		{"https://a.com/N_(x)!", "", []string{"https://a.com/N_(x)"}},
		{"<b>https://a.com</b>", "https://a.com", []string{"https://a.com"}},
		{"https://a.com", "https://b.com", []string{"https://b.com", "https://a.com"}},
		{"https://me@a.com https://", "", nil},
	} {
		if got := messageLinks(c.msg, c.more); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %q, want %q", c.msg, got, c.want)
		}
	}
}

func TestSupportLink(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "https://t.me/help": "https://t.me/help", " https://x.com/a?b=c ": "https://x.com/a?b=c",
		`https://x.com/a" /select,"c:`: "https://x.com/a%22%20/select,%22c:",
		"http://x.com":                 "", "tg://resolve?domain=x": "", "file:///c:/windows/system32/calc.exe": "", `\\host\share`: "",
		"javascript:alert(1)": "", "t.me/help": "", "https://": "", "https://a@b.com": "", "ms-settings:": "",
	} {
		if got := SupportLink(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestNewsHeaders(t *testing.T) {
	h, code := map[string]string{}, 200
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range h {
			w.Header().Set(k, v)
		}
		w.WriteHeader(code)
		fmt.Fprint(w, "trojan://p@192.0.2.1:443#A")
	}))
	defer srv.Close()
	defer TrustTestServer(srv.Client().Transport)()
	get := func() (*UserInfo, error) {
		f, err := Fetch(context.Background(), srv.URL)
		if err != nil {
			return nil, err
		}
		return f.Info, nil
	}
	if i, err := get(); err != nil || i != nil {
		t.Fatalf("%+v %v", i, err)
	}
	h["announce"], h["support-url"] = "News", "https://t.me/help"
	if i, err := get(); err != nil || !reflect.DeepEqual(*i, UserInfo{Message: "News", Support: "https://t.me/help"}) {
		t.Fatalf("%+v %v", i, err)
	}
	h["subscription-userinfo"], h["announce-url"] = "total=5", "https://a.com/news"
	if i, err := get(); err != nil || !reflect.DeepEqual(*i, UserInfo{Total: 5, Message: "News", Support: "https://t.me/help", Links: []string{"https://a.com/news"}}) {
		t.Fatalf("%+v %v", i, err)
	}
	h["announce"], code = "Device limit", 404
	if _, err := get(); err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "Device limit") {
		t.Fatal(err)
	}
}
