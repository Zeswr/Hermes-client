// Package clashapi talks to the Clash-compatible API of a running sing-box.
package clashapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"hermes/internal/i18n"
)

type Client struct {
	base   string
	secret string
	http   *http.Client // for short requests
	stream *http.Client // no timeout, for /traffic
}

// New creates a client for external_controller addr ("127.0.0.1:65090").
func New(addr, secret string) *Client {
	return &Client{
		base:   "http://" + addr,
		secret: secret,
		http:   &http.Client{Timeout: 30 * time.Second},
		stream: &http.Client{},
	}
}

// APIError is a non-2xx response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Status == http.StatusUnauthorized {
		return i18n.T("Clash API: wrong secret", "Clash API: неверный секрет")
	}
	return fmt.Sprintf("Clash API: %d %s", e.Status, e.Message)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	c.auth(req)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return readError(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) auth(req *http.Request) {
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
}

func readError(resp *http.Response) error {
	var e struct {
		Message string `json:"message"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if json.Unmarshal(raw, &e) != nil || e.Message == "" {
		e.Message = strings.TrimSpace(string(raw))
	}
	return &APIError{Status: resp.StatusCode, Message: e.Message}
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// Version returns e.g. "sing-box 1.14.1".
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	err := c.get(ctx, "/version", &v)
	return v.Version, err
}

type DelayRecord struct {
	Time  time.Time `json:"time"`
	Delay int       `json:"delay"` // ms, 0 = failed
}

type Proxy struct {
	Name    string        `json:"name"`
	Type    string        `json:"type"` // Selector, URLTest, Hysteria2, VLESS, Direct, ...
	UDP     bool          `json:"udp"`
	Now     string        `json:"now,omitempty"` // groups only
	All     []string      `json:"all,omitempty"` // groups only
	History []DelayRecord `json:"history"`
}

// LastDelay is the latest measured delay in ms; 0 if never measured or failed.
func (p Proxy) LastDelay() int {
	if len(p.History) == 0 {
		return 0
	}
	return p.History[len(p.History)-1].Delay
}

func (c *Client) Proxies(ctx context.Context) (map[string]Proxy, error) {
	var r struct {
		Proxies map[string]Proxy `json:"proxies"`
	}
	err := c.get(ctx, "/proxies", &r)
	return r.Proxies, err
}

// Member is a group member as shown in the node list.
type Member struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Delay int    `json:"delay"` // last delay, ms; 0 = unknown/failed
}

type Group struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Now     string   `json:"now"`
	Members []Member `json:"members"`
}

// Group returns a selector/urltest with its members' types and last delays.
func (c *Client) Group(ctx context.Context, name string) (*Group, error) {
	all, err := c.Proxies(ctx)
	if err != nil {
		return nil, err
	}
	p, ok := all[name]
	if !ok {
		return nil, i18n.E("Clash API: no group %q", "Clash API: группы %q нет", name)
	}
	if p.All == nil {
		return nil, i18n.E("Clash API: %q is not a group (%s)", "Clash API: %q не группа (%s)", name, p.Type)
	}
	g := &Group{Name: p.Name, Type: p.Type, Now: p.Now}
	for _, m := range p.All {
		mp := all[m]
		g.Members = append(g.Members, Member{Name: m, Type: mp.Type, Delay: mp.LastDelay()})
	}
	return g, nil
}

// Select switches a selector group to the given member.
func (c *Client) Select(ctx context.Context, group, name string) error {
	return c.do(ctx, http.MethodPut, "/proxies/"+url.PathEscape(group), map[string]string{"name": name}, nil)
}

func delayQuery(testURL string, timeout time.Duration) string {
	q := url.Values{}
	q.Set("url", testURL)
	q.Set("timeout", fmt.Sprint(timeout.Milliseconds()))
	return q.Encode()
}

// Delay measures one node (ms). A failed test returns an *APIError.
func (c *Client) Delay(ctx context.Context, name, testURL string, timeout time.Duration) (int, error) {
	var r struct {
		Delay int `json:"delay"`
	}
	path := "/proxies/" + url.PathEscape(name) + "/delay?" + delayQuery(testURL, timeout)
	err := c.get(ctx, path, &r)
	return r.Delay, err
}

// GroupDelay measures all members of a group at once. Failed members are
// absent or 0.
func (c *Client) GroupDelay(ctx context.Context, group, testURL string, timeout time.Duration) (map[string]int, error) {
	r := map[string]int{}
	path := "/group/" + url.PathEscape(group) + "/delay?" + delayQuery(testURL, timeout)
	err := c.get(ctx, path, &r)
	return r, err
}

type Metadata struct {
	Network         string `json:"network"` // tcp / udp
	Type            string `json:"type"`    // inbound, e.g. "tun/tun-in"
	SourceIP        string `json:"sourceIP"`
	SourcePort      string `json:"sourcePort"`
	DestinationIP   string `json:"destinationIP"`
	DestinationPort string `json:"destinationPort"`
	Host            string `json:"host"`
	ProcessPath     string `json:"processPath"`
}

type Connection struct {
	ID          string    `json:"id"`
	Metadata    Metadata  `json:"metadata"`
	Upload      int64     `json:"upload"`
	Download    int64     `json:"download"`
	Start       time.Time `json:"start"`
	Chains      []string  `json:"chains"` // outbound chain, last is the entry group
	Rule        string    `json:"rule"`
	RulePayload string    `json:"rulePayload"`
}

type Connections struct {
	DownloadTotal int64        `json:"downloadTotal"`
	UploadTotal   int64        `json:"uploadTotal"`
	Memory        int64        `json:"memory"`
	Connections   []Connection `json:"connections"`
}

func (c *Client) Connections(ctx context.Context) (*Connections, error) {
	var r Connections
	err := c.get(ctx, "/connections", &r)
	return &r, err
}

func (c *Client) CloseConnection(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/connections/"+url.PathEscape(id), nil, nil)
}

func (c *Client) CloseAllConnections(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/connections", nil, nil)
}

// Traffic is the current speed in bytes per second.
type Traffic struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// StreamTraffic calls fn once a second until ctx is cancelled or the core
// goes away. It returns nil when ctx is cancelled.
func (c *Client) StreamTraffic(ctx context.Context, fn func(Traffic)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/traffic", nil)
	if err != nil {
		return err
	}
	c.auth(req)
	resp, err := c.stream.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return readError(resp)
	}
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		var t Traffic
		if json.Unmarshal(sc.Bytes(), &t) == nil {
			fn(t)
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return errors.New(i18n.T("Clash API: traffic stream closed", "Clash API: поток трафика закрыт"))
}
