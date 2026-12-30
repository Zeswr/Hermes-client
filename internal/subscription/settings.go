package subscription

import (
	"context"
	"net"
	"strings"
	"time"
)

// Settings are how subscriptions are kept up to date, the same on every
// device: refreshed every Minutes unless AutoUpdate is off, downloaded through
// the tunnel or past it, with which User-Agent.
type Settings struct {
	AutoUpdate *bool `json:"auto_update,omitempty"` // nil: on
	Hours      int   `json:"hours,omitempty"`       // 0: DefaultHours (older settings)
	Minutes    int   `json:"minutes,omitempty"`     // the interval; 0: Hours
	// Direct: download past the tunnel, from the real network (for panels
	// that refuse VPN addresses); otherwise through it while connected.
	Direct    bool   `json:"direct,omitempty"`
	UserAgent string `json:"user_agent,omitempty"` // "": UserAgent
	// HideDevice: send no x-hwid and x-device-model
	HideDevice  bool   `json:"hide_device,omitempty"`
	DeviceModel string `json:"device_model,omitempty"` // "": DeviceName
	// OwnDevice: subscriptions added from now on get an ID of their own
	OwnDevice bool `json:"own_device,omitempty"`
}

// DefaultHours is the interval until one is set; MinMinutes..MaxMinutes the
// range one may be.
const (
	DefaultHours = 12
	MinMinutes   = 5
	MaxMinutes   = 30 * 24 * 60
)

func (s Settings) Auto() bool { return s.AutoUpdate == nil || *s.AutoUpdate }

func (s Settings) Interval() time.Duration {
	if s.Minutes > 0 {
		return time.Duration(max(s.Minutes, MinMinutes)) * time.Minute
	}
	h := s.Hours
	if h <= 0 {
		h = DefaultHours
	}
	return time.Duration(h) * time.Hour
}

// Due tells whether a subscription refreshed at updated should be fetched
// again now.
func (s Settings) Due(updated time.Time) bool { return s.Auto() && time.Since(updated) >= s.Interval() }

func (s Settings) Agent() string {
	if ua := strings.TrimSpace(s.UserAgent); ua != "" {
		return ua
	}
	return UserAgent
}

// FetchOptions: how Fetch reaches the panel.
type FetchOptions struct {
	UserAgent string // "": UserAgent
	// DeviceID is sent as x-hwid; "": not sent
	DeviceID string
	// DeviceModel is sent as x-device-model with it
	DeviceModel string
	// Dial replaces the system dialer (to reach the panel past the tunnel)
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}
