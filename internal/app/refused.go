package app

import (
	"context"
	"errors"
	"path/filepath"

	"hermes/internal/config"
	"hermes/internal/core"
)

// checkRun checks the config about to run, without the servers the core
// refuses. A subscription's own complete config runs as it is or not at all.
func (s *Service) checkRun(ctx context.Context, cfg []byte) ([]byte, error) {
	s.mu.Lock()
	full, tags, outbounds := s.fullSub != "", s.runTags, s.runOutbounds
	s.mu.Unlock()
	if full {
		return cfg, core.CheckConfig(ctx, s.opts.Binary, cfg, filepath.Join(s.opts.DataDir, "run"))
	}
	return s.checkConfig(ctx, cfg, tags, outbounds)
}

func (s *Service) checkConfig(ctx context.Context, cfg []byte, tags map[string]string, outbounds map[string][]byte) ([]byte, error) {
	var last *core.ConfigError
	out, err := s.refusals.Check(cfg, tags, outbounds, func(cfg []byte) error {
		err := core.CheckConfig(ctx, s.opts.Binary, cfg, filepath.Join(s.opts.DataDir, "run"))
		if errors.As(err, &last) {
			Logf("core: check: %s", last.Message)
			return checkError{last}
		}
		return err
	})
	if e := (checkError{}); errors.As(err, &e) {
		return nil, e.ConfigError
	}
	var picked *config.RefusedError
	if errors.As(err, &picked) {
		ce := &core.ConfigError{Stage: core.StageCheck, Message: picked.Error()}
		if last != nil {
			ce.Hint, ce.Raw = last.Hint, last.Raw
		}
		return nil, ce
	}
	return out, err
}

// checkError is a failed check whose text is what the core printed.
type checkError struct{ *core.ConfigError }

func (e checkError) Error() string { return e.Raw }

// refusedLocked is why the core refuses a server, or one of a chain; "" if
// it doesn't.
func (s *Service) refusedLocked(subID, tag string) string {
	if subID != chainsID {
		if n := s.p.node(NodeRef{Sub: subID, Tag: tag}); n != nil {
			return s.refusals.Reason(nodeKey(subID, tag), n.Outbound)
		}
		return ""
	}
	for _, c := range s.p.chainViews() {
		if c.Name != tag {
			continue
		}
		for _, h := range c.Hops {
			if why := s.refusedLocked(h.Sub, h.Tag); why != "" {
				return why
			}
		}
	}
	return ""
}

// outbounds are the servers as in their subscriptions, by nodeKey.
func (p *Persisted) outbounds() map[string][]byte {
	out := map[string][]byte{}
	for _, x := range p.Subs {
		if x.Result != nil && !x.full() {
			for _, n := range x.Result.Nodes {
				out[nodeKey(x.ID, n.Tag)] = n.Outbound
			}
		}
	}
	if cs := p.chainSub(); cs != nil {
		for _, n := range cs.Result.Nodes {
			out[nodeKey(chainsID, n.Tag)] = p.fingerprint(chainsID, n)
		}
	}
	return out
}
