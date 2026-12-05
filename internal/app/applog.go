package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

// Hermes' own journal: when it started and how long each step took,
// connections, retries, errors. It holds no server addresses or keys. The
// last lines are kept in memory for the Logs tab; written to
// data\hermes.log (with a crash's reason, which Go writes to a console the
// windowed app doesn't have) only while the user turned that on. Over 1 MB
// the file moves to hermes.log.1 when opened.

const (
	logLimit = 1 << 20
	logKeep  = 500 // lines kept in memory
)

var (
	logMu      sync.Mutex
	logDir     string
	logFile    *os.File
	logLines   []string
	logFlushed bool // the lines before the file was first opened are in it
)

// OpenLog sets the folder of hermes.log; SetLogFile opens it.
func OpenLog(dir string) {
	logMu.Lock()
	logDir = dir
	logMu.Unlock()
}

// SetLogFile starts or stops writing the journal to hermes.log.
func SetLogFile(on bool) {
	logMu.Lock()
	defer logMu.Unlock()
	if !on {
		if logFile != nil {
			_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
			_ = logFile.Close()
			logFile = nil
		}
		return
	}
	if logFile != nil || logDir == "" {
		return
	}
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return
	}
	path := filepath.Join(logDir, "hermes.log")
	if fi, err := os.Stat(path); err == nil && fi.Size() > logLimit {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	logFile = f
	if !logFlushed {
		logFlushed = true
		for _, l := range logLines {
			fmt.Fprintln(f, l)
		}
	}
	_ = debug.SetCrashOutput(f, debug.CrashOptions{}) // a crash's reason goes here too
}

// Logf adds a line to the journal.
func Logf(format string, args ...any) {
	line := time.Now().Format("2006-01-02 15:04:05.000") + " " + fmt.Sprintf(format, args...)
	logMu.Lock()
	defer logMu.Unlock()
	if len(logLines) == logKeep {
		logLines = append(logLines[:0], logLines[1:]...)
	}
	logLines = append(logLines, line)
	if logFile != nil {
		fmt.Fprintln(logFile, line)
	}
}

// LogLines is the journal's last lines.
func LogLines() []string {
	logMu.Lock()
	defer logMu.Unlock()
	return slices.Clone(logLines)
}

// since is a step's duration for the journal: "1.234s".
func since(t time.Time) string { return time.Since(t).Round(time.Millisecond).String() }
