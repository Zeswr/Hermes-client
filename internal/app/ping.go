package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"hermes/internal/config"
	"hermes/internal/core"
	"hermes/internal/i18n"
	"hermes/internal/ping"
	"hermes/internal/subscription"
)

// pending are the servers of the list the running core doesn't have (added
// or renamed by a refresh since the connection started).
type pending struct {
	renamed   map[string]string // nodeKey -> the running server it is
	fresh     []string          // nodeKeys to measure apart
	nodes     []subscription.Node
	tags      map[string]string
	outbounds map[string][]byte
}

func (s *Service) pendingLocked() (p pending, err error) {
	if s.fullSub != "" {
		return p, nil
	}
	nodes, keys, _, err := s.p.configNodes()
	if err != nil {
		return p, err
	}
	p.renamed, p.tags, p.outbounds = map[string]string{}, map[string]string{}, s.p.outbounds()
	running := map[string]string{}
	for k, raw := range s.runOutbounds {
		if id := config.ServerID(raw); id != "" {
			running[id] = k
		}
	}
	want := map[string]bool{}
	for i, k := range keys {
		p.tags[k] = nodes[i].Tag
		if _, ok := s.runTags[k]; ok {
			continue
		}
		if old, ok := running[config.ServerID(p.outbounds[k])]; ok {
			p.renamed[k] = old
			continue
		}
		p.fresh = append(p.fresh, k)
		want[nodes[i].Tag] = true
	}
	p.nodes = config.NodesFor(nodes, want)
	return p, nil
}

// pingInterface: tests reach servers on 127.0.0.1, which no adapter does.
var pingInterface = physicalInterface

// pingApart measures servers with a core of its own, next to the running
// one (config/ping.go).
func (s *Service) pingApart(ctx context.Context, p pending) (map[string]ping.Result, error) {
	t0 := time.Now()
	s.mu.Lock()
	c, err := config.ForPing(s.settingsLocked(), freePort, pingInterface(tunIPs()))
	nodes := p.nodes
	if err == nil {
		nodes, c.Xray, err = s.splitXrayLocked(nodes)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if c.Xray != nil {
		xray, err := s.launchXray(ctx, c.Xray, p.tags, p.outbounds)
		if err != nil {
			Logf("ping: xray: %v", err) // its servers show no reply
		}
		defer xray.Stop()
	}
	var cfg []byte
	for { // the core can't start on a server it refuses: without it
		if len(nodes) == 0 {
			return map[string]ping.Result{}, nil
		}
		for _, n := range nodes {
			if n.Type == "wireguard" {
				c.Selected = n.Tag // it looks the test's address up through this one
			}
		}
		if cfg, err = config.Build(c, nodes); err != nil {
			return nil, err
		}
		cfg, err = s.checkConfig(ctx, cfg, p.tags, p.outbounds)
		if err == nil {
			break
		}
		refused := map[string]bool{}
		for k, t := range p.tags {
			refused[t] = s.refusals.Reason(k, p.outbounds[k]) != ""
		}
		left := nodes[:0:0]
		for _, n := range nodes {
			if !refused[n.Tag] {
				left = append(left, n)
			}
		}
		if len(left) == len(nodes) {
			return nil, err
		}
		nodes, c.Selected = left, ""
	}
	dir := filepath.Join(s.opts.DataDir, "run")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	side, err := core.StartSidecar(ctx, s.opts.Binary, []string{"run", "--disable-color", "-c", "stdin", "-D", dir}, cfg, dir,
		func(line string) { Logf("ping core: %s", line) }, []string{fmt.Sprintf("127.0.0.1:%d", c.PingPort)})
	if err != nil {
		return nil, err
	}
	defer side.Stop()
	order := make([]string, len(nodes))
	for i, n := range nodes {
		order[i] = n.Tag
	}
	freshTags := make([]string, len(p.fresh))
	for i, k := range p.fresh {
		freshTags[i] = p.tags[k]
	}
	s.mu.Lock()
	slow := ping.Slow(s.p.Countries, p.fresh, freshTags)
	s.mu.Unlock()
	byTag := ping.ViaInbound(c, order, slow)
	res := map[string]ping.Result{}
	for _, k := range p.fresh {
		if r, ok := byTag[p.tags[k]]; ok {
			res[k] = r
		} else {
			res[k] = ping.Result{Delay: -1}
		}
	}
	Logf("ping: %d new servers apart in %s", len(p.fresh), since(t0))
	return res, nil
}

func newNotTested(err error) error {
	return i18n.E("new servers weren't tested: %w", "новые серверы не проверены: %w", err)
}
