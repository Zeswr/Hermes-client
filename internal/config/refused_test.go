package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

// A made-up core that refuses outbounds with "bad" set, first one first.
func pickyCheck(calls *int) func([]byte) error {
	return func(cfg []byte) error {
		*calls++
		var d struct {
			Outbounds []map[string]any `json:"outbounds"`
		}
		if err := json.Unmarshal(cfg, &d); err != nil {
			return err
		}
		tags := map[string]bool{}
		for i, o := range d.Outbounds {
			tags[fmt.Sprint(o["tag"])] = true
			switch o["bad"] {
			case "field":
				return fmt.Errorf("FATAL[0000] decode config at stdin: outbounds[%d].bad: json: unknown field \"bad\"", i)
			case "method":
				return fmt.Errorf("initialize outbound[%d]: unknown method: x", i)
			}
		}
		for _, o := range d.Outbounds {
			if t, ok := o["detour"].(string); ok && !tags[t] {
				return fmt.Errorf("dependency[%s] not found for outbound[%s]", t, o["tag"])
			}
		}
		return nil
	}
}

func TestRefusedServers(t *testing.T) {
	cfg := func(def, a string) []byte {
		return fmt.Appendf(nil, `{"outbounds":[{"type":"selector","tag":"proxy-out","outbounds":["auto-S","A","B","C","D"],"default":%q},
			{"type":"urltest","tag":"auto-S","outbounds":["A","B"]},
			{"type":"vless","tag":"A","n":12345678901234567890%s},{"type":"vless","tag":"B","bad":"method"},
			{"type":"vless","tag":"C","bad":"field","detour":"A"},{"type":"vless","tag":"D","detour":"B"},
			{"type":"vless","tag":"E","detour":"gone"},{"type":"direct","tag":"direct"}]}`, def, a)
	}
	tags := map[string]string{"kA": "A", "kB": "B", "kC": "C", "kD": "D", "kE": "E"}
	raw := map[string][]byte{"kA": []byte("a"), "kB": []byte("b"), "kC": []byte("c"), "kE": []byte("e")}
	var r Refusals
	calls := 0
	for _, pick := range []string{"A", "auto-S"} {
		out, err := r.Check(cfg(pick, ""), tags, raw, pickyCheck(&calls))
		if err != nil {
			t.Fatal(pick, err)
		}
		var d struct {
			Outbounds []map[string]json.RawMessage `json:"outbounds"`
		}
		if err := json.Unmarshal(out, &d); err != nil || len(d.Outbounds) != 8 {
			t.Fatalf("%v %s", err, out)
		}
		want := []string{"selector", "urltest", "vless", "socks", "socks", "vless", "socks", "direct"}
		for i, o := range d.Outbounds {
			if string(o["type"]) != `"`+want[i]+`"` {
				t.Errorf("outbound %d: %s, want %s", i, o["type"], want[i])
			}
		}
		if string(d.Outbounds[2]["n"]) != "12345678901234567890" {
			t.Errorf("number changed: %s", d.Outbounds[2]["n"])
		}
	}
	if calls != 4+1 { // the second time they are known
		t.Errorf("%d checks", calls)
	}
	for k, want := range map[string]string{"kA": "", "kB": "unknown method: x", "kC": `unknown field "bad"`, "kE": "dependency[gone] not found"} {
		if got := r.Reason(k, raw[k]); got != want {
			t.Errorf("%s: %q, want %q", k, got, want)
		}
	}
	if r.Reason("kB", []byte("new")) != "" {
		t.Error("a changed server is still refused")
	}
	// the picked one, one behind it in a chain, a whole group
	for pick, a := range map[string]string{"B": "", "D": "", "auto-S": `,"bad":"field"`} {
		var refused *RefusedError
		if _, err := r.Check(cfg(pick, a), tags, raw, pickyCheck(&calls)); !errors.As(err, &refused) {
			t.Errorf("%s: %v", pick, err)
		}
	}
	// not about a server: as it came
	for _, msg := range []string{"route.rules[0]: x", "initialize outbound[0]: x", "initialize outbound[99]: x", "initialize inbound[3]: x"} {
		e := errors.New(msg)
		if _, err := new(Refusals).Check(cfg("A", ""), tags, raw, func([]byte) error { return e }); err != e {
			t.Errorf("%s: %v", msg, err)
		}
	}
}
