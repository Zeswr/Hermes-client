package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"hermes/internal/i18n"
)

// Pinned sing-box build. The reference config was verified against it.
// Bump only by hand after `go test -tags integration ./...` passes.
const (
	PinnedMinor  = "1.14"
	PinnedSHA256 = "b838de45bd0b2e6ddbed1977e4745622f7dffab3b293807ff4c6b1b640fed909" // 1.14.1 windows-amd64 (1.14.4 was slow through the TUN)
)

var versionRe = regexp.MustCompile(`sing-box version (\d+\.\d+\.\d+\S*)`)

// Binary is a sing-box executable that passed the version check.
type Binary struct {
	Path    string
	Version string
}

// ProbeBinary runs `sing-box version` and verifies the minor version and,
// if sha256 is non-empty, the file checksum.
func ProbeBinary(ctx context.Context, path, sha string) (*Binary, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, i18n.E("sing-box core not found: %s", "ядро sing-box не найдено: %s", path)
	}
	if sha != "" {
		var got string
		err := retryLocked(func() (err error) {
			got, err = fileSHA256(path)
			return err
		})
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(got, sha) {
			return nil, i18n.E("sha256 of %s does not match the pinned build: %s", "sha256 ядра %s не совпадает с запиненным: %s", path, got)
		}
	}
	cmd := exec.CommandContext(ctx, path, "version")
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, i18n.E("could not run %s version: %w", "не удалось запустить %s version: %w", path, err)
	}
	m := versionRe.FindSubmatch(out)
	if m == nil {
		return nil, i18n.E("could not detect the core version: %q", "не удалось определить версию ядра: %q", firstLine(string(out)))
	}
	v := string(m[1])
	if !strings.HasPrefix(v, PinnedMinor+".") {
		return nil, i18n.E("core version %s is not supported, %s.x is required", "версия ядра %s не поддерживается, нужна %s.x", v, PinnedMinor)
	}
	return &Binary{Path: path, Version: v}, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}
