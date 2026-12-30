package app

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// Sub is one subscription (a provider). Servers of all subscriptions go into
// one config and can be picked from any of them; a subscription that is a
// complete sing-box config runs on its own while one of its servers is picked.
type Sub struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// AutoName: the name was made up (link host, "Subscription N"), not given
	// by the user, so a title from the panel replaces it on the next refresh.
	AutoName bool                 `json:"auto_name,omitempty"`
	URL      string               `json:"url,omitempty"` // empty for pasted content
	Result   *subscription.Result `json:"result"`
	Updated  time.Time            `json:"updated"`
	// Info: traffic and expiry the panel reported on the last download.
	Info *subscription.UserInfo `json:"info,omitempty"`
	// Ordered: the user moved its servers; a refresh keeps their order.
	Ordered bool `json:"ordered,omitempty"`
	// DeviceID: its own x-hwid (subscription.OwnDeviceID); "": the common one.
	DeviceID string `json:"device_id,omitempty"`
}

// AutoNode, picked instead of a server, lets the core choose the fastest
// server of the subscription. No server is named so: the parser renames
// servers with reserved tags.
const AutoNode = "auto"

// canAuto: a group to pick from needs two servers, and complete configs
// have their own groups.
func (s *Sub) canAuto() bool {
	return s.ID != chainsID && s.Result != nil && !s.full() && len(s.Result.Nodes) > 1
}

// autoTag is the urltest group of a subscription in the config.
func autoTag(subID string) string { return "auto-" + subID }

func (s *Sub) full() bool { return s.Result != nil && s.Result.Kind == subscription.KindFullConfig }

func (s *Sub) has(tag string) bool {
	if tag == AutoNode {
		return s.canAuto()
	}
	if s.Result == nil {
		return false
	}
	for _, n := range s.Result.Nodes {
		if n.Tag == tag {
			return true
		}
	}
	return false
}

// applyTitle names the subscription after the panel's title unless the user
// renamed it. A name equal to the link's host is a made-up one too
// (saved before AutoName existed).
func (s *Sub) applyTitle(title string) {
	auto := s.AutoName || s.Name == "" || (s.URL != "" && s.Name == subName("", s.URL, 0))
	if title != "" && auto {
		s.Name, s.AutoName = title, false
	}
}

// byLink finds a subscription by its link.
func (p *Persisted) byLink(link string) *Sub {
	for i := range p.Subs {
		if p.Subs[i].URL != "" && subscription.SameLink(p.Subs[i].URL, link) {
			return &p.Subs[i]
		}
	}
	return nil
}

// moveSub gives a subscription its new link; the rest of it stays. Not when
// another one has that link already: there would be two of the same.
func (p *Persisted) moveSub(s *Sub, link string) {
	if link == "" || p.byLink(link) != nil {
		return
	}
	s.AutoName = s.AutoName || s.Name == subName("", s.URL, 0) // see applyTitle
	s.URL = link
	p.Moved = subscription.AddMoved(p.Moved, link)
}

// liveCountries is Countries without servers that are gone.
func (p *Persisted) liveCountries() map[string]string {
	out := map[string]string{}
	for _, s := range p.Subs {
		if s.Result == nil {
			continue
		}
		for _, n := range s.Result.Nodes {
			if c, ok := p.Countries[nodeKey(s.ID, n.Tag)]; ok {
				out[nodeKey(s.ID, n.Tag)] = c
			}
		}
	}
	return out
}

// nodeKey identifies a server across subscriptions.
func nodeKey(subID, tag string) string { return subID + "\x00" + tag }

func (p *Persisted) sub(id string) *Sub {
	if id == chainsID {
		return p.chainSub()
	}
	for i := range p.Subs {
		if p.Subs[i].ID == id {
			return &p.Subs[i]
		}
	}
	return nil
}

// selection is the picked server, or the first one available.
func (p *Persisted) selection() (*Sub, string) {
	if s := p.sub(p.SelectedSub); s != nil && s.has(p.SelectedNode) {
		return s, p.SelectedNode
	}
	for i := range p.Subs {
		if s := &p.Subs[i]; s.Result != nil && len(s.Result.Nodes) > 0 {
			return s, s.Result.Nodes[0].Tag
		}
	}
	return nil, ""
}

// configNodes merges the servers of all subscriptions that go into the
// template (complete configs excluded). Tags must be unique in one config:
// a name found in several subscriptions gets the subscription name in front.
// keys[i] is the nodeKey of nodes[i]. Subscriptions with several servers
// get an "auto" group each.
func (p *Persisted) configNodes() (nodes []subscription.Node, keys []string, groups []config.AutoGroup, err error) {
	count := map[string]int{}
	for _, s := range p.Subs {
		if s.Result == nil || s.full() {
			continue
		}
		for _, n := range s.Result.Nodes {
			count[n.Tag]++
		}
	}
	used := map[string]bool{}
	for t := range subscription.ReservedTags {
		used[t] = true
	}
	for _, s := range p.Subs {
		if s.canAuto() {
			used[autoTag(s.ID)] = true
		}
	}
	groups = []config.AutoGroup{}
	for _, s := range p.Subs {
		if s.Result == nil || s.full() {
			continue
		}
		first := len(nodes)
		for _, n := range s.Result.Nodes {
			tag := n.Tag
			if count[tag] > 1 {
				tag = s.Name + " · " + n.Tag
			}
			base := tag
			for i := 2; used[tag]; i++ {
				tag = fmt.Sprintf("%s %d", base, i)
			}
			used[tag] = true
			nn, err := subscription.WithTag(n, tag)
			if err != nil {
				return nil, nil, nil, err
			}
			nodes = append(nodes, nn)
			keys = append(keys, nodeKey(s.ID, n.Tag))
		}
		if s.canAuto() {
			g := config.AutoGroup{Tag: autoTag(s.ID)}
			for _, n := range nodes[first:] {
				g.Outbounds = append(g.Outbounds, n.Tag)
			}
			groups = append(groups, g)
		}
	}

	// chains: the exit server under the chain's name, through the entry
	inConfig := make(map[string]string, len(keys)) // nodeKey -> tag in the config
	for i, k := range keys {
		inConfig[k] = nodes[i].Tag
	}
	unique := func(t string) string {
		base := t
		for i := 2; used[t]; i++ {
			t = fmt.Sprintf("%s %d", base, i)
		}
		used[t] = true
		return t
	}
	for _, c := range p.chainViews() {
		prev, ok := inConfig[nodeKey(c.entry().Sub, c.entry().Tag)]
		if !ok || c.broken() {
			continue // a server of the chain is gone
		}
		// each server after the first goes through the one before it; the
		// middle ones are in the config only, the last is the chain
		for i, n := range c.Nodes[1:] {
			tag, key := c.Name, nodeKey(chainsID, c.Name)
			if i < len(c.Nodes)-2 {
				tag = fmt.Sprintf("%s · %d", c.Name, i+2)
				key = nodeKey(chainHopsID, tag)
			}
			tag = unique(tag)
			nn, err := subscription.WithTag(*n, tag)
			if err == nil {
				nn.Outbound, err = withDetour(nn.Outbound, prev)
			}
			if err != nil {
				return nil, nil, nil, err
			}
			nodes = append(nodes, nn)
			keys = append(keys, key)
			prev = tag
		}
	}
	return nodes, keys, groups, nil
}

// subName names a new subscription: the panel's title, else the link's host.
func subName(title, link string, n int) string {
	if title != "" {
		return title
	}
	if u, err := url.Parse(link); err == nil && u.Hostname() != "" {
		return strings.TrimPrefix(u.Hostname(), "www.")
	}
	return i18n.F("Subscription %d", "Подписка %d", n)
}
