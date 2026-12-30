package app

// Two modes: TUN takes all traffic of the PC (the kill switch guards it);
// "proxy only" runs the core with just the local proxy, which apps are
// pointed at by its link, and leaves the rest of the PC alone.

// noTUNLocked: the core runs without a TUN (the mode, or a dev build).
func (s *Service) noTUNLocked() bool { return s.opts.DisableTUN || s.p.ProxyOnly }

// SetProxyOnly switches the mode; a running connection restarts in it.
func (s *Service) SetProxyOnly(on bool) error {
	s.mu.Lock()
	if s.p.ProxyOnly == on {
		s.mu.Unlock()
		return nil
	}
	s.p.ProxyOnly = on
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !s.running() {
		s.emitStatus()
		return nil
	}
	// the kill switch of TUN mode would cut off the apps now going past the core
	if err := s.disableKillSwitch(); err != nil {
		return err
	}
	if on {
		_ = s.restoreRegion()
		_ = s.restoreTimeZone() // the zone follows the server only in TUN mode
	}
	return s.reconnect()
}
