package app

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

// Proxy chains: traffic goes to the first server, from there to the next
// and out of the last one (sing-box's "detour" on each); sites see the
// last server's address, the ISP only the first. Chains are listed as one
// more group, "chains"; each is its last server under the chain's name, the
// ones before it are set when the config is built. A chain whose server is
// gone from its subscription stays in the list, marked, until it is deleted.

const chainsID = "chains"

// chainHopsID: the servers in the middle of a chain, in the config only.
const chainHopsID = "chain-hops"

// NodeRef names a server of a subscription.
type NodeRef struct {
	Sub string `json:"sub"`
	Tag string `json:"tag"`
}

// Chain is its servers in order, the first one connected to directly.
// Entry/Exit: a chain of two saved before chains got longer.
type Chain struct {
	Hops  []NodeRef `json:"hops,omitempty"`
	Entry *NodeRef  `json:"entry,omitempty"`
	Exit  *NodeRef  `json:"exit,omitempty"`
}

func (c Chain) hops() []NodeRef {
	if len(c.Hops) == 0 && c.Entry != nil && c.Exit != nil {
		return []NodeRef{*c.Entry, *c.Exit}
	}
	return c.Hops
}

func (c Chain) same(o Chain) bool { return slices.Equal(c.hops(), o.hops()) }

// chainView is a chain with its name and servers (nil where one is gone).
type chainView struct {
	Chain
	Name  string
	Hops  []NodeRef
	Nodes []*subscription.Node
}

func (c chainView) broken() bool   { return slices.Contains(c.Nodes, nil) }
func (c chainView) entry() NodeRef { return c.Hops[0] }

// last is the server traffic leaves from; nil when gone.
func (c chainView) last() *subscription.Node { return c.Nodes[len(c.Nodes)-1] }

// label is the protocols along the chain: "hy2 → vless+reality+xtls".
func (c chainView) label() string {
	var parts []string
	for _, n := range c.Nodes {
		if n == nil {
			parts = append(parts, "?")
		} else {
			parts = append(parts, subscription.Label(*n))
		}
	}
	return strings.Join(parts, " → ")
}

// node finds a server a chain can use: one of a subscription that goes into
// the template (not a complete config, not a chain).
func (p *Persisted) node(r NodeRef) *subscription.Node {
	for i := range p.Subs {
		s := &p.Subs[i]
		if s.ID != r.Sub || s.Result == nil || s.full() {
			continue
		}
		for j := range s.Result.Nodes {
			if s.Result.Nodes[j].Tag == r.Tag {
				return &s.Result.Nodes[j]
			}
		}
	}
	return nil
}

// chainViews names the chains "A → B → C" ("… 2" for a repeated name).
func (p *Persisted) chainViews() []chainView {
	out := make([]chainView, 0, len(p.Chains))
	used := map[string]bool{}
	for _, c := range p.Chains {
		hops := c.hops()
		if len(hops) < 2 {
			continue
		}
		v := chainView{Chain: c, Hops: hops}
		var names []string
		for _, h := range hops {
			names = append(names, h.Tag)
			v.Nodes = append(v.Nodes, p.node(h))
		}
		base := strings.Join(names, " → ")
		v.Name = base
		for i := 2; used[v.Name]; i++ {
			v.Name = fmt.Sprintf("%s %d", base, i)
		}
		used[v.Name] = true
		out = append(out, v)
	}
	return out
}

// chainSub is the working chains as a subscription, for selection: each
// server is the chain's last one under the chain's name. nil without chains.
func (p *Persisted) chainSub() *Sub {
	if len(p.Chains) == 0 {
		return nil
	}
	s := &Sub{ID: chainsID, Name: i18n.T("Chains", "Цепочки"), Result: &subscription.Result{Kind: subscription.KindLinks}}
	for _, c := range p.chainViews() {
		if c.broken() {
			continue
		}
		n := *c.last()
		n.Tag = c.Name
		s.Result.Nodes = append(s.Result.Nodes, n)
	}
	return s
}

// fingerprint is what a server's settings are in the running config: a
// chain changes when any of its servers does.
func (p *Persisted) fingerprint(subID string, n subscription.Node) []byte {
	if subID != chainsID {
		return n.Outbound
	}
	for _, c := range p.chainViews() {
		if c.Name == n.Tag && !c.broken() {
			var out []byte
			for i := len(c.Nodes) - 1; i >= 0; i-- {
				out = append(append(out, c.Nodes[i].Outbound...), '|')
			}
			return out
		}
	}
	return n.Outbound
}

// withDetour sends an outbound through another one.
func withDetour(raw json.RawMessage, detour string) (json.RawMessage, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	m["detour"] = detour
	return json.Marshal(m)
}

// AddChain adds a chain: traffic goes through the servers in order and out
// of the last one.
func (s *Service) AddChain(hops []NodeRef) error {
	c := Chain{Hops: hops}
	if err := checkHops(hops); err != nil {
		return err
	}
	s.mu.Lock()
	err := s.p.checkChain(c, -1)
	if err == nil {
		s.p.Chains = append(s.p.Chains, c)
		err = s.st.save(s.p)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.applyChange()
}

func checkHops(hops []NodeRef) error {
	if len(hops) < 2 {
		return errors.New(i18n.T("a chain needs at least two servers", "для цепочки нужно хотя бы два сервера"))
	}
	for i, h := range hops {
		if slices.Contains(hops[:i], h) {
			return errors.New(i18n.T("a server can be in a chain only once", "сервер может быть в цепочке только один раз"))
		}
	}
	return nil
}

// EditChain replaces the servers of the chain with that name; it stays
// picked if it was.
func (s *Service) EditChain(name string, hops []NodeRef) error {
	if err := checkHops(hops); err != nil {
		return err
	}
	s.mu.Lock()
	i := slices.IndexFunc(s.p.chainViews(), func(c chainView) bool { return c.Name == name })
	err := i18n.E("no chain %q", "цепочки %q нет", name)
	if i >= 0 {
		err = s.p.checkChain(Chain{Hops: hops}, i)
	}
	if err == nil {
		picked := s.p.SelectedSub == chainsID && s.p.SelectedNode == name
		s.p.Chains[i] = Chain{Hops: hops}
		delete(s.delays, nodeKey(chainsID, name))
		renamed := s.p.chainViews()[i].Name
		if picked {
			s.p.SelectedNode = renamed
		}
		config.RenameServer(s.p.Profiles, config.ServerRef{Sub: chainsID, Tag: name}, config.ServerRef{Sub: chainsID, Tag: renamed})
		err = s.st.save(s.p)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.applyChange()
}

// checkChain: its servers exist and it is new (self: the index of
// the chain being edited, -1 for a new one).
func (p *Persisted) checkChain(c Chain, self int) error {
	for _, h := range c.hops() {
		if p.node(h) == nil {
			return errors.New(i18n.T("no such server (complete configs can't be chained)",
				"такого сервера нет (серверы из полных конфигов в цепочку не входят)"))
		}
	}
	for i, o := range p.Chains {
		if i != self && c.same(o) {
			return errors.New(i18n.T("this chain exists already", "такая цепочка уже есть"))
		}
	}
	return nil
}

// DeleteChain removes a chain by its name.
func (s *Service) DeleteChain(name string) error {
	s.mu.Lock()
	views := s.p.chainViews()
	i := slices.IndexFunc(views, func(c chainView) bool { return c.Name == name })
	if i < 0 {
		s.mu.Unlock()
		return i18n.E("no chain %q", "цепочки %q нет", name)
	}
	s.p.Chains = slices.Delete(s.p.Chains, i, i+1)
	delete(s.delays, nodeKey(chainsID, name))
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.applyChange()
}
