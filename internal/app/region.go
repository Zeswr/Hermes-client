package app

import (
	"regexp"

	"hermes/internal/i18n"
)

// Country of the server: like the time zone (timezone.go), Windows takes it
// as its region while connected, for the programs that go by it. Only the
// country changes, not the formats of dates and numbers or the language.

// the user's region in Windows; tests put their own here
var currentRegion, writeRegion = windowsRegion, setWindowsRegion

var countryCode = regexp.MustCompile(`^[A-Z]{2}$`)

// setRegion switches Windows to the country, remembering its own first.
func (s *Service) setRegion(country string) error {
	if !countryCode.MatchString(country) {
		return i18n.E("no country known for the server", "страна сервера неизвестна")
	}
	cur, err := currentRegion()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.regionFail = ""
	// changed by hand meanwhile: that is the user's own one now
	if s.p.RegionSet == "" || cur != s.p.RegionSet {
		s.p.RegionRestore = cur
	}
	if s.p.RegionRestore == country { // at home: nothing to give back
		s.p.RegionRestore, s.p.RegionSet = "", ""
	} else {
		s.p.RegionSet = country
	}
	err = s.st.save(s.p) // first: a crash after the change must not lose it
	s.mu.Unlock()
	if err == nil && cur != country {
		err = writeRegion(country)
	}
	s.emitStatus()
	return err
}

// restoreRegion gives Windows its own country back if it still has the one
// Hermes set.
func (s *Service) restoreRegion() error {
	s.mu.Lock()
	own, set := s.p.RegionRestore, s.p.RegionSet
	s.mu.Unlock()
	if set == "" {
		return nil
	}
	cur, err := currentRegion()
	if err != nil {
		return err
	}
	if cur == set && own != "" {
		if err := writeRegion(own); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.p.RegionRestore, s.p.RegionSet = "", ""
	err = s.st.save(s.p)
	s.mu.Unlock()
	s.emitStatus()
	return err
}

func (s *Service) regionErr(err error) {
	s.mu.Lock()
	s.regionFail = err.Error()
	s.mu.Unlock()
	s.emitStatus()
}

// SetRegionSync turns the setting on (applied now if connected) or off
// (Windows' own country back).
func (s *Service) SetRegionSync(on bool) error {
	s.mu.Lock()
	s.p.RegionSync = on
	s.regionFail = ""
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !on {
		return s.restoreRegion()
	}
	if s.running() {
		s.syncPlace()
	}
	s.emitStatus()
	return nil
}
