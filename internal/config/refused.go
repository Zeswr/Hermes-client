package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// All servers share one config, and the core refuses it whole for a single
// server it can't read (an unknown field or method in a JSON subscription).
// It names that server, so the check here puts a dead outbound in its place
// and asks again: the others work, the refused one never answers. Its tag
// stays, and with it groups, chains and rules: what was to go through it is
// not sent elsewhere.

// Refusals remembers the refused servers while the app runs.
type Refusals struct {
	mu    sync.Mutex
	known map[string]string  // an outbound as in the config, without its tag -> reason
	nodes map[string]refusal // by the app's server key
}

type refusal struct {
	outbound []byte // as in the subscription: a changed server is no longer refused
	reason   string
}

// RefusedError: the picked server itself is refused, or its chain needs a
// refused one.
type RefusedError struct{ Tag, Reason string }

func (e *RefusedError) Error() string {
	return i18n.F("server %q is broken: %s", "сервер %q неисправен: %s", e.Tag, e.Reason)
}

// Reason is why the core refused the server; "" if it did not.
func (r *Refusals) Reason(key string, outbound []byte) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if x, ok := r.nodes[key]; ok && bytes.Equal(x.outbound, outbound) {
		return x.reason
	}
	return ""
}

// AddXray remembers the servers Xray refused; not those sing-box can run too.
func (r *Refusals) AddXray(x *Xray, tags map[string]string, outbounds map[string][]byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range x.Servers {
		if s.Broken == "" {
			continue
		}
		for key, t := range tags {
			if t == s.Tag && subscription.IsXray(outbounds[key]) {
				if r.nodes == nil {
					r.nodes = map[string]refusal{}
				}
				r.nodes[key] = refusal{outbounds[key], s.Broken}
			}
		}
	}
}

// Check runs check on a config made by Build until it passes, taking out
// the servers it refuses. tags and outbounds are the servers by the app's
// key: their tag in the config, their outbound in the subscription. An error
// not about a server is returned as check gave it.
func (r *Refusals) Check(cfg []byte, tags map[string]string, outbounds map[string][]byte, check func([]byte) error) ([]byte, error) {
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(cfg))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	dead := map[string]string{} // tag -> reason
	r.mu.Lock()
	for _, o := range serversOf(doc) {
		if reason, ok := r.known[signature(o)]; ok {
			kill(doc, o, dead, reason)
		}
	}
	r.mu.Unlock()
	for {
		if len(dead) > 0 {
			if e := pickedDead(doc, dead); e != nil {
				return nil, e
			}
			var err error
			if cfg, err = json.Marshal(doc); err != nil {
				return nil, err
			}
		}
		err := check(cfg)
		if err == nil {
			return cfg, nil
		}
		o, reason := refusedServer(doc, err.Error())
		if o == nil || dead[tagOf(o)] != "" {
			return nil, err
		}
		tag, sig := tagOf(o), signature(o)
		r.mu.Lock()
		if r.known == nil {
			r.known = map[string]string{}
		}
		if r.nodes == nil {
			r.nodes = map[string]refusal{}
		}
		r.known[sig] = reason
		for key, t := range tags {
			if t == tag {
				r.nodes[key] = refusal{outbounds[key], reason}
			}
		}
		r.mu.Unlock()
		kill(doc, o, dead, reason)
	}
}

var (
	refusedIndex   = regexp.MustCompile(`\b(outbound|endpoint)s?\[(\d+)\][^\s:]*: (.+)`)
	refusedDetour  = regexp.MustCompile(`(dependency\[.*\] not found) for (?:outbound|endpoint)\[(.*)\]`)
	refusedCircle  = regexp.MustCompile(`circular outbound dependency: .+`)
	jsonErrorStart = regexp.MustCompile(`^json: `)
)

// refusedServer finds the server a message of the core is about; nil when it
// is about something else.
func refusedServer(doc map[string]any, msg string) (map[string]any, string) {
	if m := refusedIndex.FindStringSubmatch(msg); m != nil {
		i, _ := strconv.Atoi(m[2])
		list, _ := doc[m[1]+"s"].([]any)
		if i < len(list) {
			if o, _ := list[i].(map[string]any); isServer(o) {
				return o, jsonErrorStart.ReplaceAllString(strings.TrimSpace(m[3]), "")
			}
		}
		return nil, ""
	}
	if m := refusedDetour.FindStringSubmatch(msg); m != nil {
		for _, o := range serversOf(doc) {
			if tagOf(o) == m[2] {
				return o, m[1]
			}
		}
	}
	if m := refusedCircle.FindString(msg); m != "" {
		for _, o := range serversOf(doc) { // one link of the circle is enough
			if d, _ := o["detour"].(string); d != "" && strings.Contains(m, tagOf(o)+" -> "+d) {
				return o, m
			}
		}
	}
	return nil, ""
}

func tagOf(o map[string]any) string { t, _ := o["tag"].(string); return t }

// isServer: not a group or the direct outbound Build adds.
func isServer(o map[string]any) bool {
	switch t, _ := o["type"].(string); t {
	case "", "selector", "urltest":
		return false
	case "direct":
		return tagOf(o) != "direct"
	}
	return true
}

func serversOf(doc map[string]any) (out []map[string]any) {
	for _, k := range []string{"outbounds", "endpoints"} {
		list, _ := doc[k].([]any)
		for _, x := range list {
			if o, _ := x.(map[string]any); isServer(o) {
				out = append(out, o)
			}
		}
	}
	return out
}

func signature(o map[string]any) string {
	c := make(map[string]any, len(o))
	for k, v := range o {
		if k != "tag" {
			c[k] = v
		}
	}
	b, _ := json.Marshal(c)
	return string(b)
}

// kill puts an outbound nobody listens behind in the place of o.
func kill(doc map[string]any, o map[string]any, dead map[string]string, reason string) {
	tag := tagOf(o)
	dead[tag] = reason
	stub := map[string]any{"type": "socks", "tag": tag, "server": "127.0.0.1", "server_port": 1}
	outs, _ := doc["outbounds"].([]any)
	for i, x := range outs {
		if m, _ := x.(map[string]any); m != nil && tagOf(m) == tag {
			outs[i] = stub
			return
		}
	}
	eps, _ := doc["endpoints"].([]any)
	for i, x := range eps {
		if m, _ := x.(map[string]any); m != nil && tagOf(m) == tag {
			doc["endpoints"] = append(eps[:i:i], eps[i+1:]...)
			doc["outbounds"] = append(outs, stub)
			return
		}
	}
}

// pickedDead tells whether traffic could not leave: the server the selector
// starts on is dead, one before it in its chain, or all of an auto group.
func pickedDead(doc map[string]any, dead map[string]string) *RefusedError {
	byTag := map[string]map[string]any{}
	for _, k := range []string{"outbounds", "endpoints"} {
		list, _ := doc[k].([]any)
		for _, x := range list {
			if o, _ := x.(map[string]any); o != nil {
				byTag[tagOf(o)] = o
			}
		}
	}
	var look func(tag string, depth int) *RefusedError
	look = func(tag string, depth int) *RefusedError {
		if reason, ok := dead[tag]; ok {
			return &RefusedError{tag, reason}
		}
		o := byTag[tag]
		if o == nil || depth > len(byTag) {
			return nil
		}
		if o["type"] == "urltest" {
			var first *RefusedError
			list, _ := o["outbounds"].([]any)
			for _, m := range list {
				e := look(fmt.Sprint(m), depth+1)
				if e == nil {
					return nil
				}
				if first == nil {
					first = e
				}
			}
			return first
		}
		if d, _ := o["detour"].(string); d != "" {
			return look(d, depth+1)
		}
		return nil
	}
	def, _ := byTag["proxy-out"]["default"].(string)
	return look(def, 0)
}
