package mobile

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// Proxy chains, as on Windows (internal/app/chains.go): traffic goes to the
// first server, from there to the next and out of the last one. They are
// shown as one more group, "chains"; each is its last server under the
// chain's name, sent through the ones before when the config is built.

const chainsID = "chains"

type nodeRef struct {
	Sub string `json:"sub"`
	Tag string `json:"tag"`
}

// chain is its servers in order; Entry/Exit: a chain of two saved before
// chains got longer.
type chain struct {
	Hops  []nodeRef `json:"hops,omitempty"`
	Entry *nodeRef  `json:"entry,omitempty"`
	Exit  *nodeRef  `json:"exit,omitempty"`
}

func (c chain) hops() []nodeRef {
	if len(c.Hops) == 0 && c.Entry != nil && c.Exit != nil {
		return []nodeRef{*c.Entry, *c.Exit}
	}
	return c.Hops
}

func (c chain) same(o chain) bool { return slices.Equal(c.hops(), o.hops()) }

type chainView struct {
	chain
	name  string
	hops  []nodeRef
	nodes []*subscription.Node // nil where a server is gone
}

func (c chainView) broken() bool             { return slices.Contains(c.nodes, nil) }
func (c chainView) entry() nodeRef           { return c.hops[0] }
func (c chainView) last() *subscription.Node { return c.nodes[len(c.nodes)-1] }

// label is the protocols along the chain: "hy2 → vless+reality+xtls".
func (c chainView) label() string {
	var parts []string
	for _, n := range c.nodes {
		if n == nil {
			parts = append(parts, "?")
		} else {
			parts = append(parts, subscription.Label(*n))
		}
	}
	return strings.Join(parts, " → ")
}

func (st *state) node(r nodeRef) *subscription.Node {
	for i := range st.Subs {
		if st.Subs[i].ID != r.Sub {
			continue
		}
		for j := range st.Subs[i].Nodes {
			if st.Subs[i].Nodes[j].Tag == r.Tag {
				return &st.Subs[i].Nodes[j]
			}
		}
	}
	return nil
}

// chainViews names the chains "A → B → C" ("… 2" for a repeated name).
func (st *state) chainViews() []chainView {
	out := make([]chainView, 0, len(st.Chains))
	used := map[string]bool{}
	for _, c := range st.Chains {
		hops := c.hops()
		if len(hops) < 2 {
			continue
		}
		v := chainView{chain: c, hops: hops}
		var names []string
		for _, h := range hops {
			names = append(names, h.Tag)
			v.nodes = append(v.nodes, st.node(h))
		}
		base := strings.Join(names, " → ")
		v.name = base
		for i := 2; used[v.name]; i++ {
			v.name = fmt.Sprintf("%s %d", base, i)
		}
		used[v.name] = true
		out = append(out, v)
	}
	return out
}

// chainSub is the working chains as a subscription; nil without chains.
func (st *state) chainSub() *sub {
	if len(st.Chains) == 0 {
		return nil
	}
	s := &sub{ID: chainsID, Name: i18n.T("Chains", "Цепочки")}
	for _, c := range st.chainViews() {
		if c.broken() {
			continue
		}
		n := *c.last()
		n.Tag = c.name
		s.Nodes = append(s.Nodes, n)
	}
	return s
}

// chainHops is the servers of the chain with that name.
func (st *state) chainHops(name string) []nodeRef {
	for _, c := range st.chainViews() {
		if c.name == name {
			return c.hops
		}
	}
	return nil
}

// chainLabel is the protocols of the chain with that name ("" if none).
func (st *state) chainLabel(name string) string {
	for _, c := range st.chainViews() {
		if c.name == name {
			return c.label()
		}
	}
	return ""
}

// fingerprint is a server's settings in the running config: a chain
// changes when any of its servers does.
func (st *state) fingerprint(subID string, n subscription.Node) []byte {
	if subID != chainsID {
		return n.Outbound
	}
	for _, c := range st.chainViews() {
		if c.name == n.Tag && !c.broken() {
			var out []byte
			for i := len(c.nodes) - 1; i >= 0; i-- {
				out = append(append(out, c.nodes[i].Outbound...), '|')
			}
			return out
		}
	}
	return n.Outbound
}

func withDetour(raw json.RawMessage, detour string) (json.RawMessage, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	m["detour"] = detour
	return json.Marshal(m)
}

// AddChain adds a chain: hops is the servers in order as JSON,
// [{"sub":…,"tag":…},…]; traffic goes out of the last one.
func AddChain(hops string) error {
	c, err := parseHops(hops)
	if err != nil {
		return err
	}
	mu.Lock()
	err = st.checkChain(c, -1)
	if err == nil {
		st.Chains = append(st.Chains, c)
		err = st.save()
	}
	mu.Unlock()
	if err != nil {
		return err
	}
	applyChange()
	return nil
}

func parseHops(hops string) (chain, error) {
	var c chain
	if err := json.Unmarshal([]byte(hops), &c.Hops); err != nil {
		return c, err
	}
	if len(c.Hops) < 2 {
		return c, errors.New(i18n.T("a chain needs at least two servers", "для цепочки нужно хотя бы два сервера"))
	}
	for i, h := range c.Hops {
		if slices.Contains(c.Hops[:i], h) {
			return c, errors.New(i18n.T("a server can be in a chain only once", "сервер может быть в цепочке только один раз"))
		}
	}
	return c, nil
}

// EditChain replaces the servers of the chain with that name (hops as in
// AddChain); it stays picked if it was.
func EditChain(name, hops string) error {
	c, err := parseHops(hops)
	if err != nil {
		return err
	}
	mu.Lock()
	i := slices.IndexFunc(st.chainViews(), func(v chainView) bool { return v.name == name })
	err = i18n.E("no chain %q", "цепочки %q нет", name)
	if i >= 0 {
		err = st.checkChain(c, i)
	}
	if err == nil {
		picked := st.SelSub == chainsID && st.SelNode == name
		st.Chains[i] = c
		delete(delays, nodeKey(chainsID, name))
		renamed := st.chainViews()[i].name
		if picked {
			st.SelNode = renamed
		}
		config.RenameServer(st.Profiles, config.ServerRef{Sub: chainsID, Tag: name}, config.ServerRef{Sub: chainsID, Tag: renamed})
		err = st.save()
	}
	mu.Unlock()
	if err != nil {
		return err
	}
	applyChange()
	return nil
}

// checkChain: its servers exist and it is new (self: the index of the
// chain being edited, -1 for a new one).
func (st *state) checkChain(c chain, self int) error {
	for _, h := range c.hops() {
		if st.node(h) == nil {
			return errors.New(i18n.T("no such server", "такого сервера нет"))
		}
	}
	for i, o := range st.Chains {
		if i != self && c.same(o) {
			return errors.New(i18n.T("this chain exists already", "такая цепочка уже есть"))
		}
	}
	return nil
}

// DeleteChain removes a chain by its name.
func DeleteChain(name string) error {
	mu.Lock()
	views := st.chainViews()
	i := slices.IndexFunc(views, func(c chainView) bool { return c.name == name })
	if i < 0 {
		mu.Unlock()
		return i18n.E("no chain %q", "цепочки %q нет", name)
	}
	st.Chains = slices.Delete(st.Chains, i, i+1)
	delete(delays, nodeKey(chainsID, name))
	err := st.save()
	mu.Unlock()
	if err != nil {
		return err
	}
	applyChange()
	return nil
}
