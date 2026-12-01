package clashapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// proxiesJSON is a real /proxies response from sing-box 1.14.1.
const proxiesJSON = `{"proxies": {"GLOBAL":{"all":["proxy-out","auto"],"history":[],"name":"GLOBAL","now":"proxy-out","type":"Fallback","udp":true},"proxy-out":{"type":"Selector","name":"proxy-out","udp":true,"history":[],"now":"a","all":["auto","a","b"]},"auto":{"type":"URLTest","name":"auto","udp":true,"history":[{"time":"2026-09-24T12:03:46.0081401+03:00","delay":232}],"now":"b","all":["a","b"]},"a":{"type":"Direct","name":"a","udp":true,"history":[]},"b":{"type":"Direct","name":"b","udp":true,"history":[{"time":"2026-09-24T12:03:46.0081401+03:00","delay":232}]},"direct":{"type":"Direct","name":"direct","udp":true,"history":[]}}}`

func fake(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sec" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"message":"Unauthorized"}`)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return New(strings.TrimPrefix(srv.URL, "http://"), "sec")
}

func TestGroup(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxies" {
			t.Errorf("path %s", r.URL.Path)
		}
		fmt.Fprint(w, proxiesJSON)
	})
	g, err := c.Group(context.Background(), "proxy-out")
	if err != nil {
		t.Fatal(err)
	}
	if g.Now != "a" || g.Type != "Selector" || len(g.Members) != 3 {
		t.Fatalf("%+v", g)
	}
	want := []Member{{"auto", "URLTest", 232}, {"a", "Direct", 0}, {"b", "Direct", 232}}
	for i, m := range g.Members {
		if m != want[i] {
			t.Errorf("member %d = %+v, want %+v", i, m, want[i])
		}
	}
	if _, err := c.Group(context.Background(), "a"); err == nil {
		t.Error("non-group accepted")
	}
	if _, err := c.Group(context.Background(), "nope"); err == nil {
		t.Error("missing group accepted")
	}
}

func TestSelectAndErrors(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPut || r.URL.EscapedPath() != "/proxies/proxy-out" {
			t.Errorf("%s %s", r.Method, r.URL.EscapedPath())
		}
		if string(body) == `{"name":"b"}` {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"message":"Selector update error: not found"}`)
	})
	ctx := context.Background()
	if err := c.Select(ctx, "proxy-out", "b"); err != nil {
		t.Fatal(err)
	}
	err := c.Select(ctx, "proxy-out", "zz")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 400 || ae.Message != "Selector update error: not found" {
		t.Fatalf("got %v", err)
	}

	bad := New(strings.TrimPrefix(c.base, "http://"), "wrong")
	if err := bad.Select(ctx, "proxy-out", "b"); err == nil || err.Error() != "Clash API: неверный секрет" {
		t.Fatalf("got %v", err)
	}
}

func TestDelayQuery(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		// node names with spaces must be escaped in the path
		if r.URL.EscapedPath() != "/proxies/Netherlands%20VLESS/delay" {
			t.Errorf("path %s", r.URL.EscapedPath())
		}
		if r.URL.Query().Get("url") != "https://cp.cloudflare.com/generate_204" || r.URL.Query().Get("timeout") != "5000" {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		fmt.Fprint(w, `{"delay":126}`)
	})
	d, err := c.Delay(context.Background(), "Netherlands VLESS", "https://cp.cloudflare.com/generate_204", 5*time.Second)
	if err != nil || d != 126 {
		t.Fatalf("delay %d, %v", d, err)
	}
}

func TestStreamTraffic(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		for i := 1; i <= 3; i++ {
			fmt.Fprintf(w, "{\"up\":%d,\"down\":%d}\n", i, i*10)
			w.(http.Flusher).Flush()
		}
	})
	var got []Traffic
	err := c.StreamTraffic(context.Background(), func(tr Traffic) { got = append(got, tr) })
	if err == nil {
		t.Error("closed stream must be reported")
	}
	if len(got) != 3 || got[2] != (Traffic{3, 30}) {
		t.Fatalf("got %v", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	slow := fake(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "{\"up\":1,\"down\":1}\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	if err := slow.StreamTraffic(ctx, func(Traffic) {}); err != nil {
		t.Fatalf("cancel must return nil, got %v", err)
	}
}
