package app

import (
	"strings"

	"hermes/internal/config"
)

// SetDNS sets the DNS server for sites (through the server) and the one for
// the servers' own addresses and direct sites ("" = the defaults); a running
// core restarts with them.
func (s *Service) SetDNS(remote, direct string) error {
	remote, direct = strings.TrimSpace(remote), strings.TrimSpace(direct)
	if err := config.ValidateDNS(remote); err != nil {
		return err
	}
	if err := config.ValidateDNS(direct); err != nil {
		return err
	}
	s.mu.Lock()
	same := s.p.Settings.RemoteDNS == remote && s.p.Settings.DirectDNS == direct
	s.p.Settings.RemoteDNS, s.p.Settings.DirectDNS = remote, direct
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if same {
		s.emitStatus()
		return nil
	}
	return s.reconnect()
}
