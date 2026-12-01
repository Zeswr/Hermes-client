package ping

import "testing"

func TestTraceCountry(t *testing.T) {
	cases := map[string]string{
		"fl=1\nh=cp.cloudflare.com\nloc=DE\ntls=off\n": "DE",
		"loc=XX\n": "", "loc=T1\n": "", "loc=de\n": "", "": "", "loc=DEU\n": "",
	}
	for body, want := range cases {
		if got := TraceCountry([]byte(body)); got != want {
			t.Errorf("%q: %q, want %q", body, got, want)
		}
	}
}
