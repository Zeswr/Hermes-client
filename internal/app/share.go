package app

import (
	"fmt"
	"slices"
	"strings"

	"hermes/internal/config"
	"hermes/internal/i18n"
)

// RoutingImport tells what an import added and what it had to leave out.
type RoutingImport struct {
	Names   []string `json:"names"`
	Skipped []string `json:"skipped"`
}

// ExportProfile returns a profile in the sharing format.
func (s *Service) ExportProfile(id string, withoutPaths bool) (string, error) {
	s.mu.Lock()
	i := slices.IndexFunc(s.p.Profiles, func(p config.Profile) bool { return p.ID == id })
	var p config.Profile
	if i >= 0 {
		p = cloneProfiles(s.p.Profiles[i : i+1])[0]
	}
	s.mu.Unlock()
	if i < 0 {
		return "", i18n.E("no profile %q", "профиля %q нет", id)
	}
	data, err := config.ExportProfiles([]config.Profile{p}, withoutPaths)
	return string(data), err
}

// ProfileName is used to name the exported file.
func (s *Service) ProfileName(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.p.Profiles {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}

// ImportProfiles adds the profiles found in data (Hermes, v2rayN or Xray
// format) as new ones; existing profiles are never replaced. None is made
// active.
func (s *Service) ImportProfiles(data []byte) (*RoutingImport, error) {
	im, err := config.ParseProfiles(data)
	if err != nil {
		return nil, err
	}
	res := &RoutingImport{Names: []string{}, Skipped: im.Skipped}
	if res.Skipped == nil {
		res.Skipped = []string{}
	}
	s.mu.Lock()
	taken := map[string]bool{}
	for _, p := range s.p.Profiles {
		taken[strings.ToLower(p.Name)] = true
	}
	for _, p := range im.Profiles {
		for i := range p.Rules {
			p.Rules[i] = normalizeRule(p.Rules[i])
		}
		base := p.Name
		for n := 2; taken[strings.ToLower(p.Name)]; n++ {
			p.Name = fmt.Sprintf("%s %d", base, n)
		}
		taken[strings.ToLower(p.Name)] = true
		p.ID = config.RandomSecret(8)
		s.p.Profiles = append(s.p.Profiles, p)
		res.Names = append(res.Names, p.Name)
	}
	err = s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.emitStatus()
	return res, nil
}
