package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

func TestSubscriptionMoves(t *testing.T) {
	dir := t.TempDir()
	move, broken := false, false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-hwid") == "" {
			t.Errorf("%s: no x-hwid", r.URL.Path)
		}
		if strings.HasPrefix(r.URL.Path, "/old") && move {
			w.Header().Set("New-Url", "https://"+r.Host+strings.Replace(r.URL.Path, "old", "new", 1))
		}
		if strings.HasPrefix(r.URL.Path, "/new") && broken {
			http.Error(w, "", http.StatusForbidden)
			return
		}
		fmt.Fprint(w, fixtureLinks(t, "hy2_basic", "vless_grpc"))
	}))
	defer srv.Close()
	defer subscription.TrustTestServer(srv.Client().Transport)()
	s := newService(t, dir)
	add := func(path string) string {
		t.Helper()
		r, err := s.ImportSubscription(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		return r.SubID
	}
	a, b := add("/old1"), add("/other")
	if err := s.SelectNode(a, "gRPC"); err != nil {
		t.Fatal(err)
	}
	refresh := func(want string) {
		t.Helper()
		if err := s.RefreshSubscription(a); err != nil {
			t.Fatal(err)
		}
		st := s.Status()
		if len(st.Subs) != 2 || st.Subs[0].ID != a || st.Subs[1].ID != b || st.Subs[0].URL != srv.URL+want ||
			st.Subs[0].Name != "127.0.0.1" || st.Selected != "gRPC" || st.SelectedSub != a {
			t.Fatalf("want %s: %+v", want, st)
		}
	}
	refresh("/old1")
	move, broken = true, true
	refresh("/old1")
	if s.Status().Notice || s.TakeNotice() != "" {
		t.Fatal("told of a move that didn't happen")
	}
	broken = false
	refresh("/new1")
	s = newService(t, dir) // the notice waits for the user, also over a restart
	if !s.Status().Notice || !strings.HasSuffix(s.TakeNotice(), " 127.0.0.1") || s.TakeNotice() != "" || s.Status().Notice {
		t.Fatal("the notice comes once")
	}
	refresh("/new1")
	// the old link again: the same subscription
	if id := add("/old1"); id != a || len(s.Status().Subs) != 2 || s.Status().Notice {
		t.Fatalf("old link: %+v", s.Status().Subs)
	}
	// a new one added by its old link is saved with the new one
	c := add("/old2")
	if st := s.Status(); len(st.Subs) != 3 || st.Subs[2].ID != c || st.Subs[2].URL != srv.URL+"/new2" {
		t.Fatalf("%+v", st.Subs)
	}
	// its new link is in the list already: no second one like it
	s.p.sub(b).URL = srv.URL + "/old2"
	if err := s.RefreshSubscription(b); err != nil {
		t.Fatal(err)
	}
	if u := s.p.sub(b).URL; u != srv.URL+"/old2" {
		t.Fatalf("two subscriptions with %s", u)
	}
}

// The service's message and support link follow the panel.
func TestServiceNews(t *testing.T) {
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
	s := newService(t, t.TempDir())
	r, err := s.ImportSubscription(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() error { return s.RefreshSubscription(r.SubID) }
	info := func() *subscription.UserInfo { return s.Status().Subs[0].Info }
	if s.SupportLink(r.SubID) != "https://t.me/help" || s.SupportLink("nope") != "" {
		t.Fatal(s.SupportLink(r.SubID))
	}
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
	s.p.sub(r.SubID).Info = &subscription.UserInfo{Support: "calc.exe", Links: []string{"calc.exe", "https://a.com"}} // from a wrong settings file
	if s.SupportLink(r.SubID) != "" || s.MessageLink(r.SubID, 0) != "" || s.MessageLink(r.SubID, 1) != "https://a.com" ||
		s.MessageLink(r.SubID, 2) != "" || s.MessageLink(r.SubID, -1) != "" {
		t.Fatal("opens anything")
	}
}

// Subscriptions added while the setting is on have IDs of their own, the
// rest keep the common one; adding one again is no new device.
func TestOwnDevice(t *testing.T) {
	defer i18n.Set(i18n.RU) // the file brings its language
	var hwid, model string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hwid, model = r.Header.Get("x-hwid"), r.Header.Get("x-device-model")
		fmt.Fprint(w, fixtureLinks(t, "hy2_basic", "vless_grpc"))
	}))
	defer srv.Close()
	defer subscription.TrustTestServer(srv.Client().Transport)()
	s := newService(t, t.TempDir())
	add := func(path string) string {
		t.Helper()
		hwid = ""
		if _, err := s.ImportSubscription(srv.URL + path); err != nil {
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
	if err := s.SetOwnDevice(true); err != nil {
		t.Fatal(err)
	}
	check("one there before", add("/a"), common, true)
	b, c := add("/b"), add("/c")
	check("a new one", b, common, false)
	check("two new ones", b, c, false)
	if err := s.SetSubSettings(true, 60, false, ""); err != nil {
		t.Fatal(err)
	}
	check("another after saving settings", add("/d"), common, false)
	if err := s.SetOwnDevice(false); err != nil {
		t.Fatal(err)
	}
	check("turned off", add("/b"), b, true)
	check("a new one when off", add("/e"), common, true)
	if err := s.SetOwnDevice(true); err != nil {
		t.Fatal(err)
	}
	for _, x := range s.Status().Subs {
		if strings.HasSuffix(x.URL, "/c") {
			if err := s.DeleteSubscription(x.ID); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	check("deleted and added again", add("/c"), c, true)

	file := s.ExportAll()
	if strings.Contains(fmt.Sprintf("%+v", s.Status()), "secret") {
		t.Error("the secret is in the status")
	}
	s = newService(t, t.TempDir())
	if err := s.ImportAll(file); err != nil {
		t.Fatal(err)
	}
	check("own file", add("/b"), b, true)
	check("own file, common", add("/a"), common, true)
	s = newService(t, t.TempDir())
	if err := s.ImportAll(strings.Replace(file, `"os": "windows"`, `"os": "android"`, 1)); err != nil {
		t.Fatal(err)
	}
	check("another system's file", add("/b"), b, false)
	check("another system's file, common", add("/a"), common, false)
	check("another system's file, two", add("/b"), add("/c"), false)
}
