package ping

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Cloudflare tells a Tor exit its country and may refuse the page the delay
// is measured by: that is an answer all the same. A refused trace is not.
func TestRefusedPageIsAnAnswer(t *testing.T) {
	trace := 200
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trace") {
			w.WriteHeader(trace)
			io.WriteString(w, "loc=T1\n")
			return
		}
		w.WriteHeader(403)
	}))
	defer proxy.Close()
	u, _ := url.Parse(proxy.URL)
	if d, c, err := unifiedDelay(t.Context(), u, time.Second); err != nil || d < 1 || c != Tor {
		t.Errorf("%d %q %v", d, c, err)
	}
	trace = 403
	if _, _, err := unifiedDelay(t.Context(), u, time.Second); err == nil {
		t.Error("a refused trace passed")
	}
	if s := Slow(map[string]string{"a": Tor, "b": "DE"}, []string{"a", "b"}, []string{"A", "B"}); !s["A"] || s["B"] {
		t.Errorf("slow %v", s)
	}
}

func TestTraceCountry(t *testing.T) {
	cases := map[string]string{
		"fl=1\nh=cp.cloudflare.com\nloc=DE\ntls=off\n": "DE",
		"loc=XX\n": Unknown, "loc=T1\n": Tor, "loc=T2\n": "", "loc=de\n": "", "": "", "loc=DEU\n": "",
	}
	for body, want := range cases {
		if got := TraceCountry([]byte(body)); got != want {
			t.Errorf("%q: %q, want %q", body, got, want)
		}
	}
}

func TestRemember(t *testing.T) {
	m := map[string]string{"a": "DE"}
	for _, c := range []struct{ got, want string }{{"", "DE"}, {Tor, Tor}, {"", Tor}, {"NL", "NL"}, {Unknown, ""}, {"", ""}} {
		Result{Country: c.got}.Remember(m, "a")
		if m["a"] != c.want {
			t.Errorf("%q: %q, want %q", c.got, m["a"], c.want)
		}
	}
}
