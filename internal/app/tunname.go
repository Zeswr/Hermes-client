package app

import (
	"context"
	"fmt"
)

// When a core is killed or crashes, Windows keeps its TUN adapter: the next
// core asking for the same name waits 15 s for it and fails. So a start
// after such an end takes a new name. After a clean stop the name stays, as
// Windows remembers every adapter it has seen.

func (s *Service) tunNameLocked() string { return fmt.Sprintf("hermes%d", s.p.TunTurn) }

// nextTunLocked picks the adapter of the core about to start; saved with the
// state before the start, so it also holds if Hermes itself is killed.
func (s *Service) nextTunLocked() {
	if s.noTUNLocked() {
		return
	}
	if s.p.TunLeft {
		s.p.TunTurn = (s.p.TunTurn + 1) % 1000
	}
	s.p.TunLeft = true
}

// stopCore stops the core and notes whether it closed its adapter.
func (s *Service) stopCore(ctx context.Context) error {
	running := s.mgr.PID() != 0
	err := s.mgr.Stop(ctx)
	if !running {
		return err // nothing ran, or it crashed: its adapter may be left
	}
	if err != nil || s.mgr.LastStopForced() {
		Logf("core: killed, it did not stop by itself")
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.p.TunLeft {
		s.p.TunLeft = false
		_ = s.st.save(s.p)
	}
	return nil
}
