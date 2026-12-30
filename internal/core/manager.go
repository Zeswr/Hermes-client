package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hermes/internal/i18n"
)

type State string

const (
	StateStopped  State = "stopped"
	StateChecking State = "checking"
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateStopping State = "stopping"
	StateFailed   State = "failed"
)

type Options struct {
	Binary       string        // path to sing-box.exe (already probed)
	WorkDir      string        // -D: cache.db, downloaded rule-sets, config.json
	ReadyTimeout time.Duration // default 20s
	StopTimeout  time.Duration // graceful stop before Kill, default 1.5s
	OnState      func(State, error)
	OnLog        func(line string)
	// Check checks a config before the start and returns the one to run;
	// default: CheckConfig, unchanged.
	Check func(ctx context.Context, config []byte) ([]byte, error)
}

// Manager owns exactly one sing-box child process. It only ever signals or
// kills the process it started itself — never other sing-box instances.
type Manager struct {
	opts Options
	job  *killOnClose
	logs *ring

	mu     sync.Mutex
	state  State
	err    error
	cmd    *exec.Cmd
	exited chan struct{}
	forced bool
}

func NewManager(opts Options) (*Manager, error) {
	if opts.ReadyTimeout == 0 {
		opts.ReadyTimeout = 20 * time.Second
	}
	if opts.StopTimeout == 0 {
		// sing-box with a TUN exits in a fraction of a second or hangs on
		// closing connections; the user waits meanwhile, offline
		opts.StopTimeout = 1500 * time.Millisecond
	}
	var err error
	if opts.WorkDir, err = filepath.Abs(opts.WorkDir); err != nil {
		return nil, err
	}
	job, err := newKillOnClose()
	if err != nil {
		return nil, fmt.Errorf("job object: %w", err)
	}
	return &Manager{opts: opts, job: job, logs: newRing(1000), state: StateStopped}, nil
}

func (m *Manager) State() (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, m.err
}

// Logs returns up to n last lines of core output.
func (m *Manager) Logs(n int) []string { return m.logs.tail(n) }

// Reset clears a failed state once the user gave up on the connection.
func (m *Manager) Reset() {
	m.mu.Lock()
	if m.cmd != nil || m.state != StateFailed {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	m.set(StateStopped, nil)
}

// PID of the running core, 0 if none.
func (m *Manager) PID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == nil || m.cmd.Process == nil {
		return 0
	}
	return m.cmd.Process.Pid
}

// LastStopForced reports whether the last Stop had to kill the process.
func (m *Manager) LastStopForced() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.forced
}

func (m *Manager) set(s State, err error) {
	m.mu.Lock()
	m.state, m.err = s, err
	m.mu.Unlock()
	if m.opts.OnState != nil {
		m.opts.OnState(s, err)
	}
}

// Start validates config with `sing-box check`, runs it and waits until the
// core is ready. Returned errors are *ConfigError when sing-box rejected the
// config.
func (m *Manager) Start(ctx context.Context, config []byte) error {
	m.mu.Lock()
	if m.state != StateStopped && m.state != StateFailed {
		m.mu.Unlock()
		return i18n.E("the core is already running (%s)", "ядро уже запущено (%s)", m.state)
	}
	m.state = StateChecking
	m.mu.Unlock()
	m.set(StateChecking, nil)

	fail := func(err error) error { m.set(StateFailed, err); return err }

	if err := os.MkdirAll(m.opts.WorkDir, 0o755); err != nil {
		return fail(err)
	}
	// The config holds server passwords: it goes to the core over stdin and
	// is never written to disk. Remove a file left by earlier versions.
	_ = os.Remove(filepath.Join(m.opts.WorkDir, "config.json"))
	if m.opts.Check != nil {
		var err error
		if config, err = m.opts.Check(ctx, config); err != nil {
			return fail(err)
		}
	} else if err := CheckConfig(ctx, m.opts.Binary, config, m.opts.WorkDir); err != nil {
		return fail(err)
	}

	started := new(atomic.Bool)
	out := &lineWriter{fn: func(line string) {
		if strings.Contains(line, "sing-box started") {
			started.Store(true)
		}
		m.logs.add(line)
		if m.opts.OnLog != nil {
			m.opts.OnLog(line)
		}
	}}
	m.logs.reset()
	last := LastAddr(config)
	var cmd *exec.Cmd
	err := retryLocked(func() error {
		cmd = exec.Command(m.opts.Binary, "run", "--disable-color", "-c", "stdin", "-D", m.opts.WorkDir)
		cmd.Stdin = bytes.NewReader(config)
		cmd.Dir = m.opts.WorkDir
		cmd.Stdout, cmd.Stderr = out, out
		prepareCore(cmd)
		return cmd.Start()
	})
	if err != nil {
		return fail(i18n.E("could not start the core: %w", "не удалось запустить ядро: %w", err))
	}
	if err := m.job.assign(cmd.Process.Pid); err != nil {
		m.logs.add("hermes: job object: " + err.Error())
	}
	exited := make(chan struct{})
	m.mu.Lock()
	m.cmd, m.exited, m.forced = cmd, exited, false
	m.mu.Unlock()
	m.set(StateStarting, nil)

	go func() {
		waitErr := cmd.Wait()
		out.flush()
		m.onExit(cmd, waitErr)
		close(exited)
	}()

	return m.waitReady(ctx, cmd, exited, started, last, ReadyAddr(config))
}

// settle: Windows loses the packets of the first moments after the TUN's
// routes appear (up to 80 ms were seen), and an app waits a second to send
// one again.
const settle = 120 * time.Millisecond

func (m *Manager) waitReady(ctx context.Context, cmd *exec.Cmd, exited <-chan struct{}, started *atomic.Bool, last, addr string) error {
	begin := time.Now()
	var up time.Time // when the last step of the start was seen
	deadline := time.NewTimer(m.opts.ReadyTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()

	for {
		select {
		case <-exited:
			// onExit already moved the state; report why.
			_, err := m.State()
			if err == nil {
				err = errors.New(i18n.T("start cancelled", "запуск отменён"))
			}
			return err
		case <-ctx.Done():
			_ = m.Stop(context.Background())
			return ctx.Err()
		case <-deadline.C:
			_ = m.Stop(context.Background())
			err := i18n.E("the core was not ready within %s", "ядро не стало готово за %s", m.opts.ReadyTimeout)
			m.set(StateFailed, err)
			return err
		case <-tick.C:
			elapsed := time.Since(begin)
			if up.IsZero() && (started.Load() || last != "" && dialOK(last)) {
				up = time.Now()
			}
			ready := (!up.IsZero() && time.Since(up) >= settle) ||
				(addr != "" && elapsed > time.Second && dialOK(addr)) ||
				(addr == "" && elapsed > 2*time.Second)
			if !ready {
				continue
			}
			m.mu.Lock()
			if m.cmd != cmd || m.state != StateStarting {
				m.mu.Unlock()
				continue // exit or Stop in progress; the exited branch reports it
			}
			m.state = StateRunning
			m.mu.Unlock()
			m.set(StateRunning, nil)
			return nil
		}
	}
}

func (m *Manager) onExit(cmd *exec.Cmd, waitErr error) {
	m.mu.Lock()
	if m.cmd != cmd {
		m.mu.Unlock()
		return
	}
	prev := m.state
	m.cmd = nil
	m.mu.Unlock()

	if prev == StateStopping {
		m.set(StateStopped, nil)
		return
	}
	stage := StageRun
	if prev == StateStarting {
		stage = StageStart
	}
	tail := strings.Join(m.logs.tail(40), "\n")
	var err error
	if ce := ParseFatal(stage, tail); ce != nil {
		err = ce
	} else {
		err = &ConfigError{Stage: stage, Message: i18n.F("the core process exited (%v)", "процесс ядра завершился (%v)", waitErr), Raw: tail}
	}
	m.set(StateFailed, err)
}

// Stop shuts the core down: CTRL_BREAK first, Kill after StopTimeout.
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	cmd, exited := m.cmd, m.exited
	if cmd == nil {
		m.mu.Unlock()
		return nil
	}
	m.state = StateStopping
	m.mu.Unlock()
	m.set(StateStopping, nil)

	if err := interrupt(cmd.Process.Pid); err != nil {
		m.logs.add("hermes: graceful stop failed: " + err.Error())
		return m.kill(ctx, cmd, exited)
	}
	select {
	case <-exited:
		return nil
	case <-time.After(m.opts.StopTimeout):
		m.logs.add("hermes: core did not exit in time, killing")
		return m.kill(ctx, cmd, exited)
	case <-ctx.Done():
		return m.kill(context.Background(), cmd, exited)
	}
}

// Kill stops the core at once, without a graceful stop: Windows is
// shutting down and gives a few seconds for everything.
func (m *Manager) Kill(ctx context.Context) error {
	m.mu.Lock()
	cmd, exited := m.cmd, m.exited
	if cmd == nil {
		m.mu.Unlock()
		return nil
	}
	m.state = StateStopping
	m.mu.Unlock()
	return m.kill(ctx, cmd, exited)
}

func (m *Manager) kill(ctx context.Context, cmd *exec.Cmd, exited <-chan struct{}) error {
	m.mu.Lock()
	m.forced = true
	m.mu.Unlock()
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	select {
	case <-exited:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Check runs `sing-box check` on a config file. Returns *ConfigError on rejection.
func Check(ctx context.Context, binary, configPath, workDir string) error {
	config, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	return CheckConfig(ctx, binary, config, workDir)
}

// CheckConfig runs `sing-box check` on a config passed over stdin.
func CheckConfig(ctx context.Context, binary string, config []byte, workDir string) error {
	workDir, _ = filepath.Abs(workDir)
	var out []byte
	err := retryLocked(func() (err error) {
		cmd := exec.CommandContext(ctx, binary, "check", "--disable-color", "-c", "stdin", "-D", workDir)
		cmd.Stdin = bytes.NewReader(config)
		hideWindow(cmd)
		out, err = cmd.CombinedOutput()
		return err
	})
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return i18n.E("could not run sing-box check: %w", "не удалось запустить sing-box check: %w", err)
	}
	if ce := ParseFatal(StageCheck, string(out)); ce != nil {
		return ce
	}
	return &ConfigError{Stage: StageCheck, Message: firstLine(string(out)), Raw: string(out)}
}

// retryLocked retries fn while the executable is locked by another process,
// typically an antivirus scanning a freshly written sing-box.exe.
func retryLocked(fn func() error) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = fn(); err == nil || !isFileLocked(err) {
			return err
		}
		time.Sleep(300 * time.Millisecond)
	}
	return err
}

// dialOK: a local port accepts connections. Windows tries a closed one again
// and again, for the whole timeout, so that is short: an open one answers at
// once.
func dialOK(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}
