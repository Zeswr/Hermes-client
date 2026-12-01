package app

import (
	"context"
	"strings"
	"time"

	"hermes/internal/clashapi"
	"hermes/internal/config"
)

// watchAuto keeps AutoNow up to date while connected: the server the picked
// "Auto" group uses. The core re-tests the servers every few minutes and may
// move to another one.
func (s *Service) watchAuto(ctx context.Context, c *clashapi.Client) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	tested := ""
	for {
		s.mu.Lock()
		subID, group := s.autoGroupLocked()
		s.mu.Unlock()
		if group != "" && group != tested {
			// the group has no pick until its first test, which the core
			// would run only on the first connection: test it right away
			tested = group
			_, _ = c.GroupDelay(ctx, group, config.URLTestURL, 5*time.Second)
		}
		if group != "" {
			if g, err := c.Group(ctx, group); err == nil {
				s.mu.Lock()
				changed := false
				if id, _ := s.autoGroupLocked(); id == subID { // still picked
					now := ""
					prefix := subID + "\x00"
					for k, v := range s.runTags {
						if v == g.Now && strings.HasPrefix(k, prefix) {
							now = strings.TrimPrefix(k, prefix)
						}
					}
					changed = now != s.autoNow
					s.autoNow = now
				}
				s.mu.Unlock()
				if changed {
					s.emitStatus()
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// autoGroupLocked is the running urltest group when "Auto" is picked.
func (s *Service) autoGroupLocked() (subID, group string) {
	sub, tag := s.p.selection()
	if sub == nil || tag != AutoNode || s.fullSub != "" {
		return "", ""
	}
	return sub.ID, s.runTags[nodeKey(sub.ID, AutoNode)]
}
