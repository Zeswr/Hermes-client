package mobile

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hermes/internal/subscription"
)

// The same as on Windows (internal/app/moved_test.go).
func TestSubscriptionMoves(t *testing.T) {
	oldSt, oldDir := st, dataDir
	defer func() { st, dataDir = oldSt, oldDir }()
	dataDir = t.TempDir()
	st = loadState()
	reply := ""
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-hwid") == "" {
			t.Errorf("%s: no x-hwid", r.URL.Path)
		}
		if strings.HasPrefix(r.URL.Path, "/old") && reply != "" {
			w.Header().Set("New-Url", "https://"+r.Host+strings.Replace(r.URL.Path, "old", "new", 1))
		}
		if strings.HasPrefix(r.URL.Path, "/new") {
			fmt.Fprint(w, reply)
			return
		}
		fmt.Fprint(w, "trojan://p@192.0.2.1:443#A\ntrojan://p@192.0.2.1:443#B")
	}))
	defer srv.Close()
	defer subscription.TrustTestServer(srv.Client().Transport)()
	for _, p := range []string{"/old1", "/other"} {
		if err := AddSubscription(srv.URL + p); err != nil {
			t.Fatal(err)
		}
	}
	a, b := st.Subs[0].ID, st.Subs[1].ID
	if err := Select(a, "B"); err != nil {
		t.Fatal(err)
	}
	check := func(id, want string) {
		t.Helper()
		if err := RefreshSubscription(id); err != nil {
			t.Fatal(err)
		}
		if s, tag := st.selection(); st.sub(id).URL != srv.URL+want || st.Subs[0].ID != a || st.Subs[1].ID != b ||
			st.sub(a).Name != "127.0.0.1" || s.ID != a || tag != "B" {
			t.Fatalf("want %s: %+v", want, st.Subs)
		}
	}
	reply = `{"outbounds":[{"type":"trojan","tag":"X"}],"route":{}}` // a complete config: not for Android
	check(a, "/old1")
	if TakeNotice() != "" {
		t.Fatal("told of a move that didn't happen")
	}
	reply = "trojan://p@192.0.2.2:443#B\ntrojan://p@192.0.2.2:443#C"
	check(a, "/new1")
	st = loadState()
	if !strings.HasSuffix(TakeNotice(), " 127.0.0.1") || TakeNotice() != "" {
		t.Fatal("the notice comes once")
	}
	if err := AddSubscription(srv.URL + "/old1"); err != nil || len(st.Subs) != 2 { // the old link again
		t.Fatalf("%v %+v", err, st.Subs)
	}
	st.sub(b).URL = srv.URL + "/old1" // its new link is in the list already
	check(b, "/old1")
}

// The same as on Windows.
func TestServiceNews(t *testing.T) {
	oldSt, oldDir := st, dataDir
	defer func() { st, dataDir = oldSt, oldDir }()
	dataDir = t.TempDir()
	st = loadState()
	news, support, body := "Hello", "https://t.me/help", "trojan://p@192.0.2.1:443#A"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if news != "" {
			w.Header().Set("Announce", news)
		}
		if support != "" {
			w.Header().Set("Support-Url", support)
		}
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	defer subscription.TrustTestServer(srv.Client().Transport)()
	if err := AddSubscription(srv.URL); err != nil {
		t.Fatal(err)
	}
	refresh := func() error { return RefreshSubscription(st.Subs[0].ID) }
	info := func() *subscription.UserInfo { return st.Subs[0].Info }
	check := func(msg, link string) {
		t.Helper()
		i := info()
		if i == nil {
			i = &subscription.UserInfo{}
		}
		if i.Message != msg || i.Support != link {
			t.Fatalf("%+v", i)
		}
	}
	check("Hello", "https://t.me/help")
	news, support = "New", "file:///c:/windows/system32/calc.exe"
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	check("New", "")
	news, body = "Device limit", "" // why there are no servers; the old ones stay
	if err := refresh(); err == nil || !strings.Contains(err.Error(), "Device limit") {
		t.Fatal(err)
	}
	check("New", "")
	news, support, body = "", "", "trojan://p@192.0.2.1:443#A"
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	check("", "")
}

// Subscriptions added while the setting is on have IDs of their own, the
// rest keep the common one; adding one again is no new device.
func TestOwnDevice(t *testing.T) {
	oldSt, oldDir := st, dataDir
	defer func() { st, dataDir = oldSt, oldDir }()
	dataDir = t.TempDir()
	st = loadState()
	var hwid, model string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hwid, model = r.Header.Get("x-hwid"), r.Header.Get("x-device-model")
		fmt.Fprint(w, "hysteria2://p@h.example:443?sni=s.example#A\nhysteria2://p@h.example:444?sni=s.example#B")
	}))
	defer srv.Close()
	defer subscription.TrustTestServer(srv.Client().Transport)()
	add := func(path string) string {
		t.Helper()
		hwid = ""
		if err := AddSubscription(srv.URL + path); err != nil {
			t.Fatal(err)
		}
		if model != subscription.DeviceName(hwid) {
			t.Fatalf("%s: %q with the name %q", path, hwid, model)
		}
		return hwid
	}
	common := add("/a")
	check := func(what, got, want string, same bool) {
		t.Helper()
		if got == "" || (got == want) != same {
			t.Fatalf("%s: %q and %q", what, got, want)
		}
	}
	if err := SetOwnDevice(true); err != nil {
		t.Fatal(err)
	}
	check("one there before", add("/a"), common, true)
	b, c := add("/b"), add("/c")
	check("a new one", b, common, false)
	check("two new ones", b, c, false)
	if err := SetSubSettings(true, 60, false, ""); err != nil {
		t.Fatal(err)
	}
	check("another after saving settings", add("/d"), common, false)
	if err := SetOwnDevice(false); err != nil {
		t.Fatal(err)
	}
	check("turned off", add("/b"), b, true)
	check("a new one when off", add("/e"), common, true)
	if err := SetOwnDevice(true); err != nil {
		t.Fatal(err)
	}
	for _, x := range st.Subs {
		if strings.HasSuffix(x.URL, "/c") {
			if err := DeleteSubscription(x.ID); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	check("deleted and added again", add("/c"), c, true)

	file := ExportAll()
	if strings.Contains(Status(), "secret") {
		t.Error("the secret is in the status")
	}
	dataDir = t.TempDir()
	st = loadState()
	if err := ImportAll(file); err != nil {
		t.Fatal(err)
	}
	check("own file", add("/b"), b, true)
	check("own file, common", add("/a"), common, true)
	dataDir = t.TempDir()
	st = loadState()
	if err := ImportAll(strings.Replace(file, `"os": "android"`, `"os": "windows"`, 1)); err != nil {
		t.Fatal(err)
	}
	check("another system's file", add("/b"), b, false)
	check("another system's file, common", add("/a"), common, false)
	check("another system's file, two", add("/b"), add("/c"), false)
}
