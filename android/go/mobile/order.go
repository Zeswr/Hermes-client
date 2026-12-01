package mobile

import (
	"encoding/json"
	"errors"
	"slices"

	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// The user orders the groups and the servers inside each; a subscription's
// servers keep that order when it is refreshed, new ones go to the end.

// sortGroups puts the views in the user's group order; groups it doesn't
// name keep theirs, after the named ones.
func (st *state) sortGroups(v []subView) {
	pos := map[string]int{}
	for i, id := range st.GroupOrder {
		pos[id] = i
	}
	idx := map[string]int{}
	for i, g := range v {
		if k, ok := pos[g.ID]; ok {
			idx[g.ID] = k
		} else {
			idx[g.ID] = len(st.GroupOrder) + i
		}
	}
	slices.SortStableFunc(v, func(a, b subView) int { return idx[a.ID] - idx[b.ID] })
}

// SetGroupOrder keeps the groups in the order of idsJSON (["id", …]).
func SetGroupOrder(idsJSON string) error {
	var ids []string
	if err := json.Unmarshal([]byte(idsJSON), &ids); err != nil {
		return err
	}
	mu.Lock()
	st.GroupOrder = ids
	err := st.save()
	mu.Unlock()
	if err == nil {
		notify()
	}
	return err
}

// SetNodeOrder puts the servers of a group (chains by name) in the order of
// tagsJSON (["tag", …]).
func SetNodeOrder(subID, tagsJSON string) error {
	var tags []string
	if err := json.Unmarshal([]byte(tagsJSON), &tags); err != nil {
		return err
	}
	mu.Lock()
	err := setNodeOrderLocked(subID, tags)
	if err == nil {
		err = st.save()
	}
	mu.Unlock()
	if err == nil {
		notify()
	}
	return err
}

func setNodeOrderLocked(subID string, tags []string) error {
	changed := errors.New(i18n.T("the server list changed meanwhile", "список серверов успел измениться"))
	if subID == chainsID {
		views := st.chainViews()
		if len(views) != len(st.Chains) || len(tags) != len(views) {
			return changed
		}
		var picked *chain
		if st.SelSub == chainsID {
			if i := slices.IndexFunc(views, func(v chainView) bool { return v.name == st.SelNode }); i >= 0 {
				c := st.Chains[i]
				picked = &c
			}
		}
		out := make([]chain, 0, len(views))
		used := make([]bool, len(views))
		for _, t := range tags {
			i := slices.IndexFunc(views, func(v chainView) bool { return v.name == t })
			if i < 0 || used[i] {
				return changed
			}
			used[i] = true
			out = append(out, st.Chains[i])
		}
		st.Chains = out
		if picked != nil { // names come from the order ("A → B 2")
			for _, v := range st.chainViews() {
				if v.chain.same(*picked) {
					st.SelNode = v.name
					break
				}
			}
		}
		return nil
	}
	s := st.sub(subID)
	if s == nil {
		return errors.New(i18n.T("no such subscription", "такой подписки нет"))
	}
	nodes, err := subscription.Reordered(s.Nodes, tags)
	if err != nil {
		return err
	}
	s.Nodes = nodes
	s.Ordered = s.URL != ""
	return nil
}
