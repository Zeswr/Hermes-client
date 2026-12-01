package app

import (
	"os"
	"slices"
	"strings"

	"hermes/internal/config"
)

// Lists of the user's own, list:name in rules: a link to a sing-box .srs or
// .json, or plain text (a domain, IP or subnet per line).

// AddCustomList adds a list, or replaces the one of the same name.
func (s *Service) AddCustomList(name, link string) error {
	l := config.CustomList{Name: strings.ToLower(strings.TrimSpace(name)), URL: strings.TrimSpace(link)}
	if err := config.CheckCustomList(l); err != nil {
		return err
	}
	s.mu.Lock()
	if i := slices.IndexFunc(s.p.CustomLists, func(c config.CustomList) bool { return c.Name == l.Name }); i >= 0 {
		s.p.CustomLists[i] = l
		_ = os.Remove(config.RuleSetPath(s.ruleSetDir(), "list-"+l.Name)) // fetched again from the new link
	} else {
		s.p.CustomLists = append(s.p.CustomLists, l)
	}
	return s.customListsChanged(l.Name)
}

// DeleteCustomList removes a list; rules naming it match nothing until it
// is back.
func (s *Service) DeleteCustomList(name string) error {
	s.mu.Lock()
	s.p.CustomLists = slices.DeleteFunc(s.p.CustomLists, func(c config.CustomList) bool { return c.Name == name })
	_ = os.Remove(config.RuleSetPath(s.ruleSetDir(), "list-"+name))
	return s.customListsChanged(name)
}

// customListsChanged saves (s.mu held, released here) and reconnects if the
// active profile uses the list.
func (s *Service) customListsChanged(name string) error {
	config.SetCustomLists(s.p.CustomLists)
	used := false
	for _, rs := range config.AllRuleSets([]config.Profile{s.p.activeProfile()}) {
		used = used || rs.Tag == "list-"+name
	}
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if used {
		return s.reconnect()
	}
	s.emitStatus()
	return nil
}
