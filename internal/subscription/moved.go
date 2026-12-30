package subscription

import (
	"context"
	neturl "net/url"
	"slices"
	"strings"
	"time"

	"hermes/internal/i18n"
)

// The New-Url header (Happ's, sent by Dionysus): the panel's subscriptions
// moved to another address. The saved link follows it.

// movedTimeout is short: while the new address doesn't answer, every
// refresh waits for it.
const movedTimeout = 15 * time.Second

// newURL is the link the header gives for one downloaded from old, "" if
// there is nothing to follow. The old link's #name goes along.
func newURL(header, old string) string {
	header = strings.TrimSpace(header)
	if header == "" || len(header) > 2048 {
		return ""
	}
	u, err := neturl.Parse(header)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || SameLink(header, old) {
		return ""
	}
	link := u.String()
	if _, name, ok := strings.Cut(old, "#"); ok && u.Fragment == "" {
		link = strings.TrimSuffix(link, "#") + "#" + name
	}
	return link
}

// SameLink compares subscription links; their #names don't matter.
func SameLink(a, b string) bool {
	norm := func(s string) string {
		s, _, _ = strings.Cut(strings.TrimSpace(s), "#")
		u, err := neturl.Parse(s)
		if err != nil {
			return s
		}
		u.Host = strings.TrimSuffix(strings.ToLower(u.Host), ":443")
		return u.String()
	}
	return norm(a) == norm(b)
}

// FetchMoved is FetchWith that follows New-Url, once: a New-Url in the
// second reply is ignored, or two addresses could send us in circles.
// Fetched.NewURL is left only if the new address gave servers usable takes;
// the data is then from there. Otherwise it is "" and the data is the first
// reply's: the next refresh tries again.
func FetchMoved(ctx context.Context, link string, o FetchOptions, usable func(*Result) bool) (*Fetched, error) {
	f, err := FetchWith(ctx, link, o)
	if err != nil || f.NewURL == "" {
		return f, err
	}
	to := f.NewURL
	f.NewURL = ""
	ctx, cancel := context.WithTimeout(ctx, movedTimeout)
	defer cancel()
	moved, err := FetchWith(ctx, to, o)
	if err != nil {
		return f, nil
	}
	if r, err := Parse(moved.Data); err != nil || len(r.Nodes) == 0 || !usable(r) {
		return f, nil
	}
	moved.NewURL = to
	return moved, nil
}

// AddMoved notes the host of a link for MovedNotice.
func AddMoved(hosts []string, link string) []string {
	u, err := neturl.Parse(link)
	if err != nil || slices.Contains(hosts, u.Hostname()) {
		return hosts
	}
	return append(hosts, u.Hostname())
}

// MovedNotice tells the user of it. The host only: the link is a key.
func MovedNotice(hosts []string) string {
	if len(hosts) == 0 {
		return ""
	}
	return i18n.F("The subscription moved to %s", "Подписка переехала на %s", strings.Join(hosts, ", "))
}
