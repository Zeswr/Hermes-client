package subscription

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"hermes/internal/version"
)

// x-hwid goes out only when there is an ID, and in the form Remnawave takes.
func TestDeviceID(t *testing.T) {
	id := NewDeviceID()
	if !regexp.MustCompile(`^[a-zA-Z0-9=-]{10,64}$`).MatchString(id) || id == NewDeviceID() {
		t.Fatalf("bad ID %q", id)
	}
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Values("x-hwid")
		if r.UserAgent() != "Hermes/"+version.Version {
			t.Errorf("User-Agent %q", r.UserAgent())
		}
	}))
	defer srv.Close()
	defer TrustTestServer(srv.Client().Transport)()
	if _, err := FetchWith(context.Background(), srv.URL, FetchOptions{DeviceID: id}); err != nil || len(got) != 1 || got[0] != id {
		t.Fatalf("%v, sent %v", err, got)
	}
	if _, err := Fetch(context.Background(), srv.URL); err != nil || len(got) != 0 {
		t.Fatalf("%v, sent %v without an ID", err, got)
	}
}
