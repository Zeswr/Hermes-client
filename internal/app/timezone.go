package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"hermes/internal/config"
	"hermes/internal/i18n"
)

// Time zone of the server: with the setting on, Windows takes the time
// zone of the place the server's address is in after every connect and
// server switch, and gets its own one back on disconnect, on quit and on the
// next start after a crash. Windows has one time zone for everything: the
// clock in the tray changes too. The place comes from ipwho.is, asked
// through the tunnel, so it sees the server's address only.

const tzLookupURL = "https://ipwho.is/?fields=success,timezone"

// syncTimeZone looks the server's time zone up and sets it, in the
// background; errors go to the log only.
func (s *Service) syncTimeZone() {
	s.mu.Lock()
	on := s.p.TZSync && !s.noTUNLocked() // without a TUN the lookup wouldn't go through the server
	c := s.settingsLocked()
	s.mu.Unlock()
	if !on {
		return
	}
	go func() {
		zone, err := lookupTimeZone(c)
		if err == nil {
			err = s.setTimeZone(zone)
		}
		if err != nil {
			s.tzErr(err)
		}
	}()
}

func (s *Service) tzErr(err error) {
	s.mu.Lock()
	s.tzLastErr = err.Error()
	s.mu.Unlock()
	s.emitStatus()
}

// lookupTimeZone asks where the server's address is, through the core.
func lookupTimeZone(c config.Settings) (string, error) {
	proxy := &url.URL{Scheme: "socks5", User: url.UserPassword(config.SocksUser, c.SocksPassword),
		Host: fmt.Sprintf("127.0.0.1:%d", c.MixedPort)}
	hc := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tzLookupURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", i18n.E("time zone of the server: %w", "часовой пояс сервера: %w", err)
	}
	defer resp.Body.Close()
	var r struct {
		Success  bool `json:"success"`
		Timezone struct {
			ID string `json:"id"`
		} `json:"timezone"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || !r.Success || r.Timezone.ID == "" {
		return "", errors.New(i18n.T("time zone of the server: the lookup gave no answer", "часовой пояс сервера: сервис не ответил"))
	}
	return r.Timezone.ID, nil
}

// setTimeZone switches Windows to the IANA zone, remembering its own first.
func (s *Service) setTimeZone(iana string) error {
	win, err := windowsZone(iana)
	if err != nil {
		return err
	}
	cur, err := currentZone()
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.p.TZRestore == "" {
		if cur == win {
			s.mu.Unlock()
			return nil // already there
		}
		s.p.TZRestore = cur
		if err := s.st.save(s.p); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	s.tzLastErr, s.tzNow = "", iana
	s.mu.Unlock()
	if cur != win {
		if err := setZone(win); err != nil {
			return err
		}
	}
	s.emitStatus()
	return nil
}

// restoreTimeZone gives Windows its own time zone back, if Hermes changed it.
func (s *Service) restoreTimeZone() error {
	s.mu.Lock()
	own := s.p.TZRestore
	s.mu.Unlock()
	if own == "" {
		return nil
	}
	if err := setZone(own); err != nil {
		return err
	}
	s.mu.Lock()
	s.p.TZRestore, s.tzNow = "", ""
	err := s.st.save(s.p)
	s.mu.Unlock()
	s.emitStatus()
	return err
}

// SetTimeZoneSync turns the setting on (applied now if connected) or off
// (Windows' own time zone back).
func (s *Service) SetTimeZoneSync(on bool) error {
	s.mu.Lock()
	s.p.TZSync = on
	s.tzLastErr = ""
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !on {
		return s.restoreTimeZone()
	}
	if s.running() {
		s.syncTimeZone()
	}
	s.emitStatus()
	return nil
}
