package subscription

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const movedOld = "trojan://p@192.0.2.1:443#Old"
const movedNew = "trojan://p@192.0.2.2:443#New"

func TestNewURL(t *testing.T) {
	const old = "https://old.example.com/TOKEN#My%20VPN"
	for in, want := range map[string]string{
		"": "", "  ": "",
		"https://old.example.com/TOKEN":                        "",
		"https://OLD.example.com:443/TOKEN":                    "",
		"http://new.example.com/T":                             "",
		"new.example.com/T":                                    "",
		"//new.example.com/T":                                  "",
		"https:///T":                                           "",
		"https://:8443/T":                                      "",
		"https://user:pw@new.example.com/T":                    "",
		"https://user@new.example.com/T":                       "",
		"file:///etc/passwd":                                   "",
		"https://new.example.com/%zz":                          "",
		" https://new.example.com:8443/T?a=b ":                 "https://new.example.com:8443/T?a=b#My%20VPN",
		"https://new.example.com/T#Name":                       "https://new.example.com/T#Name",
		"https://new.example.com/" + strings.Repeat("a", 3000): "",
	} {
		if got := newURL(in, old); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestFetchMoved(t *testing.T) {
	var hits []string
	var reply func(w http.ResponseWriter, r *http.Request)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		if r.Header.Get("x-hwid") != "ABCDEFGHIJ" || r.Header.Get("x-device-model") != "PC" || r.UserAgent() != "UA" {
			t.Errorf("%s got %v", r.URL.Path, r.Header)
		}
		if r.URL.Path == "/old" {
			w.Header().Set("New-Url", "https://"+r.Host+"/new")
			fmt.Fprint(w, movedOld)
			return
		}
		reply(w, r)
	}))
	defer srv.Close()
	defer TrustTestServer(srv.Client().Transport)()
	yes := func(*Result) bool { return true }
	for _, c := range []struct {
		name   string
		reply  func(w http.ResponseWriter, r *http.Request)
		usable func(*Result) bool
		moved  bool
	}{
		{"moved", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, movedNew) }, yes, true},
		{"points back", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("New-Url", "https://"+r.Host+"/old")
			fmt.Fprint(w, movedNew)
		}, yes, true},
		{"403", func(w http.ResponseWriter, r *http.Request) { http.Error(w, movedNew, 403) }, yes, false},
		{"404", func(w http.ResponseWriter, r *http.Request) { http.Error(w, movedNew, 404) }, yes, false},
		{"empty", func(w http.ResponseWriter, r *http.Request) {}, yes, false},
		{"no servers", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"outbounds":[{"type":"direct"}],"route":{}}`)
		}, yes, false},
		{"a page", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>Hello</html>") }, yes, false},
		{"cut off", func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) }, yes, false},
		{"not usable", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, movedNew) }, func(*Result) bool { return false }, false},
	} {
		hits, reply = nil, c.reply
		f, err := FetchMoved(context.Background(), srv.URL+"/old#Name", FetchOptions{UserAgent: "UA", DeviceID: "ABCDEFGHIJ", DeviceModel: "PC"}, c.usable)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		url, data := "", movedOld
		if c.moved {
			url, data = srv.URL+"/new#Name", movedNew
		}
		if f.NewURL != url || string(f.Data) != data || f.Title != "Name" {
			t.Errorf("%s: %q %q %q", c.name, f.NewURL, f.Data, f.Title)
		}
		if hits[0] != "/old" || hits[1] != "/new" || (c.moved && len(hits) != 2) {
			t.Errorf("%s: requests %v", c.name, hits)
		}
	}
	// an address where nobody answers
	dead := httptest.NewTLSServer(nil)
	dead.Close()
	src := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("New-Url", dead.URL+"/new")
		fmt.Fprint(w, movedOld)
	}))
	defer src.Close()
	defer TrustTestServer(src.Client().Transport)()
	if f, err := FetchMoved(context.Background(), src.URL, FetchOptions{}, yes); err != nil || f.NewURL != "" || string(f.Data) != movedOld {
		t.Errorf("dead address: %+v %v", f, err)
	}
}

// The link is a key: a failed download must not show it.
func TestFetchErrorHidesLink(t *testing.T) {
	dead := httptest.NewTLSServer(nil)
	dead.Close()
	if _, err := Fetch(context.Background(), dead.URL+"/SECRET"); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("%v", err)
	}
}
