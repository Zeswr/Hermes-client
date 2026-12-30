package core

import (
	"bytes"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"sync"
)

// ring keeps the last N log lines.
type ring struct {
	mu    sync.Mutex
	lines []string
	next  int
	full  bool
}

func newRing(n int) *ring { return &ring{lines: make([]string, n)} }

func (r *ring) add(line string) {
	r.mu.Lock()
	r.lines[r.next] = line
	r.next = (r.next + 1) % len(r.lines)
	if r.next == 0 {
		r.full = true
	}
	r.mu.Unlock()
}

func (r *ring) reset() {
	r.mu.Lock()
	r.next, r.full = 0, false
	r.mu.Unlock()
}

func (r *ring) tail(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	size := r.next
	if r.full {
		size = len(r.lines)
	}
	if n <= 0 || n > size {
		n = size
	}
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = r.lines[(r.next-n+i+len(r.lines))%len(r.lines)]
	}
	return out
}

// lineWriter splits process output into lines.
type lineWriter struct {
	mu  sync.Mutex
	buf []byte
	fn  func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.fn(strings.TrimRight(string(w.buf[:i]), "\r"))
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.fn(strings.TrimRight(string(w.buf), "\r"))
		w.buf = nil
	}
}

// ReadyAddr picks a TCP address that answers once the core is up: the first
// mixed/socks/http inbound, otherwise the Clash API. Empty if none.
func ReadyAddr(config []byte) string {
	var c struct {
		Inbounds []struct {
			Type       string `json:"type"`
			Listen     string `json:"listen"`
			ListenPort int    `json:"listen_port"`
		} `json:"inbounds"`
		Experimental struct {
			ClashAPI struct {
				ExternalController string `json:"external_controller"`
			} `json:"clash_api"`
		} `json:"experimental"`
	}
	if json.Unmarshal(config, &c) != nil {
		return ""
	}
	for _, in := range c.Inbounds {
		switch in.Type {
		case "mixed", "socks", "http":
			if in.ListenPort > 0 {
				return net.JoinHostPort(loopbackFor(in.Listen), strconv.Itoa(in.ListenPort))
			}
		}
	}
	if ec := c.Experimental.ClashAPI.ExternalController; ec != "" {
		if host, port, err := net.SplitHostPort(ec); err == nil {
			return net.JoinHostPort(loopbackFor(host), port)
		}
	}
	return ""
}

// LastAddr is the Clash API's address: sing-box opens it as the last step of
// its start, after the TUN and the inbounds, so once it answers the core is
// up. "" if the config has none, or something else holds the port now.
func LastAddr(config []byte) string {
	var c struct {
		Experimental struct {
			ClashAPI struct {
				ExternalController string `json:"external_controller"`
			} `json:"clash_api"`
		} `json:"experimental"`
	}
	if json.Unmarshal(config, &c) != nil {
		return ""
	}
	host, port, err := net.SplitHostPort(c.Experimental.ClashAPI.ExternalController)
	if err != nil {
		return ""
	}
	addr := net.JoinHostPort(loopbackFor(host), port)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return ""
	}
	l.Close()
	return addr
}

func loopbackFor(listen string) string {
	switch listen {
	case "", "0.0.0.0", "::":
		return "127.0.0.1"
	}
	return listen
}
