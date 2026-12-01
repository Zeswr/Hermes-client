package core

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os/exec"
	"sync"
	"time"

	"hermes/internal/i18n"
)

// Sidecar is a helper process that runs next to the core (Xray for the
// servers sing-box can't dial). It gets its config over stdin, dies with
// Hermes (a kill-on-close job) and is killed outright on Stop: it holds no
// system state to clean up.
type Sidecar struct {
	cmd  *exec.Cmd
	job  *killOnClose
	done chan struct{}
	mu   sync.Mutex
	err  error
}

// StartSidecar runs bin with args, the config on stdin, and waits until every
// address in ready accepts connections.
func StartSidecar(ctx context.Context, bin string, args []string, config []byte, dir string, logf func(string), ready []string) (*Sidecar, error) {
	job, err := newKillOnClose()
	if err != nil {
		return nil, fmt.Errorf("job object: %w", err)
	}
	out := &lineWriter{fn: logf}
	cmd := exec.Command(bin, args...)
	cmd.Stdin = bytes.NewReader(config)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return nil, i18n.E("could not start %s: %w", "не удалось запустить %s: %w", bin, err)
	}
	if err := job.assign(cmd.Process.Pid); err != nil {
		logf("hermes: job object: " + err.Error())
	}
	s := &Sidecar{cmd: cmd, job: job, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		out.flush()
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
		close(s.done)
	}()

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return nil, i18n.E("%s exited at start: %v", "%s завершился при запуске: %v", bin, s.Err())
		case <-ctx.Done():
			s.Stop()
			return nil, ctx.Err()
		case <-deadline.C:
			s.Stop()
			return nil, i18n.E("%s was not ready within 10s", "%s не запустился за 10 с", bin)
		case <-tick.C:
			if allListen(ready) {
				return s, nil
			}
		}
	}
}

func allListen(addrs []string) bool {
	for _, a := range addrs {
		c, err := net.DialTimeout("tcp", a, 300*time.Millisecond)
		if err != nil {
			return false
		}
		c.Close()
	}
	return true
}

// HideWindow keeps a helper command from opening a console window.
func HideWindow(cmd *exec.Cmd) { hideWindow(cmd) }

// Err is why the process exited (nil while it runs).
func (s *Sidecar) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Exited is closed when the process ends.
func (s *Sidecar) Exited() <-chan struct{} { return s.done }

// Stop kills the process and waits for it.
func (s *Sidecar) Stop() {
	if s == nil {
		return
	}
	select {
	case <-s.done:
		return
	default:
	}
	_ = s.cmd.Process.Kill()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
}
