package app

import (
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// Servers pasted as share links (vless://, hy2://…) are not a subscription:
// they go into one "Servers" group, where each can be deleted or moved.
const manualID = "manual"

// addManualLocked appends pasted servers to the manual group, renaming ones
// whose names are taken there.
func (s *Service) addManualLocked(r *subscription.Result) (*Sub, error) {
	m := s.p.sub(manualID)
	if m == nil {
		s.p.Subs = append(s.p.Subs, Sub{ID: manualID, Result: &subscription.Result{Kind: subscription.KindLinks}})
		m = &s.p.Subs[len(s.p.Subs)-1]
	}
	taken := map[string]bool{}
	for _, n := range m.Result.Nodes {
		taken[n.Tag] = true
	}
	for _, n := range r.Nodes {
		tag := n.Tag
		for i := 2; taken[tag]; i++ {
			tag = n.Tag + " " + strconv.Itoa(i)
		}
		taken[tag] = true
		nn, err := subscription.WithTag(n, tag)
		if err != nil {
			return nil, err
		}
		m.Result.Nodes = append(m.Result.Nodes, nn)
	}
	m.Result.Skipped = r.Skipped
	return m, nil
}

// DeleteNode removes one server of the manual group.
func (s *Service) DeleteNode(subID, tag string) error {
	s.mu.Lock()
	m := s.p.sub(subID)
	if m == nil || subID != manualID || !m.has(tag) {
		s.mu.Unlock()
		return i18n.E("server %q can't be deleted here", "сервер %q здесь удалить нельзя", tag)
	}
	m.Result.Nodes = slices.DeleteFunc(m.Result.Nodes, func(n subscription.Node) bool { return n.Tag == tag })
	delete(s.delays, nodeKey(subID, tag))
	if len(m.Result.Nodes) == 0 {
		s.p.Subs = slices.DeleteFunc(s.p.Subs, func(x Sub) bool { return x.ID == manualID })
	}
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.applyChange()
}

// EditNode puts the server of an edited link in place of one of the manual
// group; a new name carries the selection, chains and rules with it.
func (s *Service) EditNode(subID, tag, link string) (string, error) {
	s.mu.Lock()
	m := s.p.sub(subID)
	if m == nil || subID != manualID || !m.has(tag) {
		s.mu.Unlock()
		return "", i18n.E("server %q can't be edited here", "сервер %q здесь изменить нельзя", tag)
	}
	n, err := subscription.Edited(m.Result.Nodes, tag, link)
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	i := slices.IndexFunc(m.Result.Nodes, func(x subscription.Node) bool { return x.Tag == tag })
	m.Result.Nodes[i] = n
	oldKey, newKey := nodeKey(subID, tag), nodeKey(subID, n.Tag)
	delete(s.delays, oldKey)
	if n.Tag != tag {
		if s.p.SelectedSub == subID && s.p.SelectedNode == tag {
			s.p.SelectedNode = n.Tag
		}
		config.RenameServer(s.p.Profiles, config.ServerRef{Sub: subID, Tag: tag}, config.ServerRef{Sub: subID, Tag: n.Tag})
		before := s.p.chainViews() // chains are named after their servers
		for ci := range s.p.Chains {
			c := &s.p.Chains[ci]
			c.Hops = c.hops()
			c.Entry, c.Exit = nil, nil
			for hi := range c.Hops {
				if c.Hops[hi] == (NodeRef{subID, tag}) {
					c.Hops[hi].Tag = n.Tag
				}
			}
		}
		after, picked := s.p.chainViews(), s.p.SelectedNode
		for ci, v := range before {
			if s.p.SelectedSub == chainsID && v.Name == picked {
				s.p.SelectedNode = after[ci].Name
			}
			if v.Name != after[ci].Name { // rules follow
				config.RenameServer(s.p.Profiles, config.ServerRef{Sub: chainsID, Tag: v.Name}, config.ServerRef{Sub: chainsID, Tag: after[ci].Name})
			}
		}
	}
	delete(s.p.Countries, oldKey) // the address may be another one
	delete(s.p.Countries, newKey)
	err = s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	return n.Tag, s.applyChange()
}

// MoveNode moves a server of the manual group up (-1) or down (+1).
func (s *Service) MoveNode(subID, tag string, delta int) error {
	s.mu.Lock()
	m := s.p.sub(subID)
	if m == nil || subID != manualID {
		s.mu.Unlock()
		return i18n.E("servers of a subscription keep its order", "серверы подписки идут в её порядке")
	}
	nodes := m.Result.Nodes
	i := slices.IndexFunc(nodes, func(n subscription.Node) bool { return n.Tag == tag })
	j := i + delta
	if i < 0 || j < 0 || j >= len(nodes) {
		s.mu.Unlock()
		return nil
	}
	nodes[i], nodes[j] = nodes[j], nodes[i]
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.emitStatus() // order doesn't matter to the core
	return nil
}

// applyChange follows a change of subscriptions or servers. The core is
// restarted only if the server in use changed its settings or isn't in the
// running config; if the selection just moved to another server the core
// already has, its selector is switched live. Other added, removed or renamed
// servers wait until they're picked (SelectNode restarts then) or until the
// next reconnect.
func (s *Service) applyChange() error {
	if !s.running() {
		s.emitStatus()
		return nil
	}
	s.mu.Lock()
	sub, tag := s.p.selection()
	restart := true
	key := ""
	if sub != nil {
		key = nodeKey(sub.ID, tag)
	}
	switch {
	case sub == nil:
	case s.fullSub != "":
		restart = sub.ID != s.fullSub || !bytes.Equal(sub.Result.FullConfig, s.runFull)
	case tag == AutoNode:
		// the running group must hold exactly the subscription's servers
		_, ok := s.runTags[key]
		restart = !ok || !s.runsAllLocked(sub)
	default:
		for _, n := range sub.Result.Nodes {
			if n.Tag == tag {
				old, ok := s.runOutbounds[key]
				restart = sub.full() || !ok || !bytes.Equal(old, s.p.fingerprint(sub.ID, n))
			}
		}
	}
	if s.fullSub == "" && !maps.Equal(s.runRules, s.ruleServersLocked()) {
		restart = true // a server of a rule changed or is gone
	}
	switchTo := ""
	if !restart && key != s.runSelected {
		switchTo = tag
	}
	empty := len(s.p.Subs) == 0
	s.mu.Unlock()
	switch {
	case empty:
		return s.Disconnect()
	case restart:
		return s.reconnect()
	case switchTo != "":
		return s.SelectNode(sub.ID, switchTo)
	}
	s.emitStatus()
	return nil
}

// ruleServersLocked: the servers rules of the active profile send traffic
// through, each as it is now ("": gone, those rules block).
func (s *Service) ruleServersLocked() map[string]string {
	out := map[string]string{}
	for _, r := range s.p.activeProfile().Routing().Servers() {
		fp := ""
		if r.Sub == chainsID {
			for _, c := range s.p.chainViews() {
				if c.Name == r.Tag && !c.broken() {
					fp = string(s.p.fingerprint(chainsID, subscription.Node{Tag: c.Name}))
				}
			}
		} else if sub := s.p.sub(r.Sub); sub != nil && sub.Result != nil && !sub.full() {
			for _, n := range sub.Result.Nodes {
				if n.Tag == r.Tag {
					fp = string(n.Outbound)
				}
			}
		}
		out[nodeKey(r.Sub, r.Tag)] = fp
	}
	return out
}

// runsAllLocked: the running config has all servers of the subscription as
// they are now, and none it no longer has.
func (s *Service) runsAllLocked(sub *Sub) bool {
	running := 0
	for k := range s.runOutbounds {
		if strings.HasPrefix(k, sub.ID+"\x00") {
			running++
		}
	}
	if running != len(sub.Result.Nodes) {
		return false
	}
	for _, n := range sub.Result.Nodes {
		if old, ok := s.runOutbounds[nodeKey(sub.ID, n.Tag)]; !ok || !bytes.Equal(old, n.Outbound) {
			return false
		}
	}
	return true
}
