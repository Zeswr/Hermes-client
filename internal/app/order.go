package app

import (
	"errors"
	"slices"

	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// The user orders the groups (subscriptions, "Servers", "Chains") and the
// servers inside each. A subscription's servers keep that order when it is
// refreshed; new ones go to the end.

// sortGroups puts the views in the user's group order; groups it doesn't
// name (added later) keep theirs, after the named ones.
func (p *Persisted) sortGroups(v []SubView) {
	pos := map[string]int{}
	for i, id := range p.GroupOrder {
		pos[id] = i
	}
	key := func(i int, id string) int {
		if k, ok := pos[id]; ok {
			return k
		}
		return len(p.GroupOrder) + i
	}
	idx := map[string]int{}
	for i, g := range v {
		idx[g.ID] = key(i, g.ID)
	}
	slices.SortStableFunc(v, func(a, b SubView) int { return idx[a.ID] - idx[b.ID] })
}

// SetGroupOrder keeps the groups in the order of ids.
func (s *Service) SetGroupOrder(ids []string) error {
	s.mu.Lock()
	s.p.GroupOrder = slices.Clone(ids)
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.emitStatus()
	return nil
}

// SetNodeOrder puts the servers of a group (chains by name) in the order of
// tags. The running core doesn't care about the order.
func (s *Service) SetNodeOrder(subID string, tags []string) error {
	s.mu.Lock()
	err := s.setNodeOrderLocked(subID, tags)
	if err == nil {
		err = s.st.save(s.p)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.emitStatus()
	return nil
}

func (s *Service) setNodeOrderLocked(subID string, tags []string) error {
	changed := errors.New(i18n.T("the server list changed meanwhile", "список серверов успел измениться"))
	if subID == chainsID {
		views := s.p.chainViews()
		if len(views) != len(s.p.Chains) || len(tags) != len(views) {
			return changed
		}
		out := make([]Chain, 0, len(views))
		for _, t := range tags {
			i := slices.IndexFunc(views, func(v chainView) bool { return v.Name == t })
			if i < 0 {
				return changed
			}
			out = append(out, s.p.Chains[i])
			views[i].Name = "\x00" // used
		}
		// names come from the order ("A → B 2"): the picked chain keeps its
		// place in the list, its name may change
		before := s.p.chainViews()
		pick := -1
		if s.p.SelectedSub == chainsID {
			pick = slices.IndexFunc(before, func(v chainView) bool { return v.Name == s.p.SelectedNode })
		}
		var picked *Chain
		if pick >= 0 {
			c := s.p.Chains[pick]
			picked = &c
		}
		s.p.Chains = out
		if picked != nil {
			after := s.p.chainViews()
			for _, v := range after {
				if v.Chain.same(*picked) {
					s.p.SelectedNode = v.Name
					break
				}
			}
		}
		return nil
	}
	sub := s.p.sub(subID)
	if sub == nil || sub.Result == nil {
		return errNoSub(subID)
	}
	if sub.full() {
		return errors.New(i18n.T("a complete config keeps its own order", "у полного конфига свой порядок"))
	}
	nodes, err := subscription.Reordered(sub.Result.Nodes, tags)
	if err != nil {
		return err
	}
	sub.Result.Nodes = nodes
	sub.Ordered = sub.URL != ""
	return nil
}
