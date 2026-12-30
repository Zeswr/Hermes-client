package subscription

import (
	"net/http"
	neturl "net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"hermes/internal/i18n"
)

// What the service tells its users: Announce (Happ, Throne, 3x-ui) is a
// message, Announce-Url (v2RayTun, INCY) its link, Support-Url (also
// Hiddify, v2rayNG, Marzban) a link for help.

const maxMessage = 500

// addNews puts both headers into info; nil stays nil when there are none.
func addNews(info *UserInfo, h http.Header) *UserInfo {
	msg, link := message(h.Get("Announce")), SupportLink(h.Get("Support-Url"))
	if msg == "" && link == "" {
		return info
	}
	if info == nil {
		info = &UserInfo{}
	}
	info.Message, info.Support = msg, link
	if msg != "" {
		info.Links = messageLinks(msg, SupportLink(h.Get("Announce-Url")))
	}
	return info
}

var linkRE = regexp.MustCompile(`https://[^\s<>"«»“”]+`)

// messageLinks finds the links in a message; more is the one sent apart.
func messageLinks(msg, more string) []string {
	const maxLinks = 5
	var links []string
	for _, l := range linkRE.FindAllString(msg, -1) {
		l = strings.TrimRight(l, ".,;:!?'’…*_`")
		if !strings.Contains(l, "(") { // "(see https://…)", not ".../Name_(x)"
			l, _, _ = strings.Cut(l, ")")
		}
		if SupportLink(l) != "" && !slices.Contains(links, l) && len(links) < maxLinks {
			links = append(links, l)
		}
	}
	if more != "" && !slices.Contains(links, more) {
		links = append([]string{more}, links...)
	}
	return links
}

// message decodes "text" or "base64:…", as Profile-Title. It is shown as
// plain text; characters that could disguise it are dropped.
func message(h string) string {
	h = strings.TrimSpace(h)
	if b64, ok := strings.CutPrefix(h, "base64:"); ok {
		b, err := decodeBase64([]byte(b64))
		if err != nil {
			return ""
		}
		h = string(b)
	}
	h = strings.ToValidUTF8(strings.ReplaceAll(h, "\r\n", "\n"), "")
	h = strings.Map(func(r rune) rune {
		const joiner = '\u200d' // of emoji
		if r != '\n' && r != joiner && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, h)
	for strings.Contains(h, "\n\n\n") {
		h = strings.ReplaceAll(h, "\n\n\n", "\n\n")
	}
	if r := []rune(h); len(r) > maxMessage {
		h = string(r[:maxMessage]) + "…"
	}
	return strings.TrimSpace(h)
}

// SupportLink is the link if it may be opened: https only (Telegram's are
// too), as another scheme could start any program. "" otherwise.
func SupportLink(link string) string {
	u, err := neturl.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(link) > 2048 {
		return ""
	}
	return strings.ReplaceAll(u.String(), `"`, "%22")
}

// Explain adds the service's message to an error: panels say there why a
// subscription has no servers (a device limit, no traffic left).
func (i *UserInfo) Explain(err error) error {
	if err == nil || i == nil || i.Message == "" {
		return err
	}
	return i18n.E("%w. The service says: %s", "%w. Сообщение сервиса: %s", err, i.Message)
}
