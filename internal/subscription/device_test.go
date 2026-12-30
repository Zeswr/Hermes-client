package subscription

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestDeviceName(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		id := NewDeviceID()
		n := DeviceName(id)
		if n != DeviceName(id) || !regexp.MustCompile(`^([A-Z][a-z]+ [A-Z][a-z]+|[a-z]+-[1-9][0-9])$`).MatchString(n) {
			t.Fatalf("name %q of %q", n, id)
		}
		if ok, err := CheckDeviceModel(n); err != nil || ok != n {
			t.Fatalf("made-up name refused: %q %v", n, err)
		}
		seen[n] = true
	}
	if len(seen) < 180 {
		t.Fatalf("%d names for 200 IDs", len(seen))
	}
	for kind, re := range map[bool]string{true: `^[A-Z][a-z]+ [A-Z][a-z]+$`, false: `^[a-z]+-[1-9][0-9]$`} {
		old := ""
		for range 200 {
			n := NewDeviceName(kind, old)
			if n == old || !regexp.MustCompile(re).MatchString(n) {
				t.Fatalf("%v: %q after %q", kind, n, old)
			}
			old = n
		}
	}
	// the names panels already show stay
	if a, b := DeviceName("ABCDEFGHIJ"), DeviceName("ABCDEFGHIK"); a != "Misty Turtle" || b != "mango-10" {
		t.Fatalf("%q %q", a, b)
	}
	for _, bad := range []string{"Телефон", "a\r\nX-Evil: 1", strings.Repeat("a", 65)} {
		if _, err := CheckDeviceModel(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// Both headers go out, or neither.
func TestDeviceHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header }))
	defer srv.Close()
	defer TrustTestServer(srv.Client().Transport)()
	id, own := NewDeviceID(), OwnDeviceID("secret", "https://a/1")
	if own != OwnDeviceID("secret", " https://a/1 ") || own == OwnDeviceID("secret", "https://b/1") ||
		own == OwnDeviceID("other", "https://a/1") || !deviceID.MatchString(own) {
		t.Fatalf("own ID %q", own)
	}
	for _, c := range []struct {
		set       Settings
		own       string
		id, model string
	}{
		{Settings{}, "", id, DeviceName(id)},
		{Settings{DeviceModel: "My PC"}, "", id, "My PC"},
		{Settings{DeviceModel: "My PC"}, own, own, DeviceName(own)},
		{Settings{HideDevice: true}, own, "", ""},
		{Settings{DeviceModel: "My PC", HideDevice: true}, "", "", ""},
	} {
		h, m := c.set.Device(id, c.own)
		if _, err := FetchWith(context.Background(), srv.URL, FetchOptions{DeviceID: h, DeviceModel: m}); err != nil {
			t.Fatal(err)
		}
		if got.Get("x-hwid") != c.id || got.Get("x-device-model") != c.model {
			t.Errorf("%+v sent %q %q", c.set, got.Get("x-hwid"), got.Get("x-device-model"))
		}
	}
}
