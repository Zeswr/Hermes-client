package core

import (
	"fmt"
	"regexp"
	"strings"

	"hermes/internal/i18n"
)

// Stage tells where sing-box rejected the config.
type Stage string

const (
	StageCheck Stage = "check" // `sing-box check`
	StageStart Stage = "start" // `sing-box run` exited during startup
	StageRun   Stage = "run"   // process died after it was running
)

// ConfigError is a sing-box failure prepared for showing to the user.
type ConfigError struct {
	Stage   Stage
	Path    string // JSON path in the config, e.g. "route.rules[0].outbond"; may be empty
	Message string // sing-box message without the path and log prefix
	Hint    string // human explanation in the UI language; may be empty
	Raw     string // full output tail, for the "details" spoiler
}

func (e *ConfigError) Error() string {
	var b strings.Builder
	switch e.Stage {
	case StageCheck:
		b.WriteString(i18n.T("config check failed", "конфиг не прошёл проверку"))
	case StageStart:
		b.WriteString(i18n.T("core failed to start", "ядро не запустилось"))
	default:
		b.WriteString(i18n.T("core crashed", "ядро аварийно завершилось"))
	}
	if e.Path != "" {
		b.WriteString(i18n.T(" at ", " в "))
		b.WriteString(e.Path)
	}
	b.WriteString(": ")
	b.WriteString(e.Message)
	if e.Hint != "" {
		b.WriteString(" — ")
		b.WriteString(e.Hint)
	}
	return b.String()
}

var (
	ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	// "FATAL[0000] message" / "ERROR[0012] message"
	levelRe = regexp.MustCompile(`^(FATAL|ERROR|PANIC)\[\d+\]\s*(.*)$`)
	// "decode config at <file>: <rest>" (file path may contain "C:"; or "stdin")
	decodeRe = regexp.MustCompile(`^decode config at (?:.+?\.json|stdin): (.*)$`)
	// "initialize outbound[4]: <rest>"
	initRe = regexp.MustCompile(`^initialize (inbound|outbound|endpoint|service|dns server|rule-set)\[(\d+)\]: (.*)$`)
	// leading JSON path without spaces: "route.rules[0].outbond: <rest>"
	pathRe = regexp.MustCompile(`^([A-Za-z_][\w]*(?:\[\d+\]|\.[A-Za-z_]\w*)*): (.*)$`)
)

var sectionByKind = map[string]string{
	"inbound":    "inbounds",
	"outbound":   "outbounds",
	"endpoint":   "endpoints",
	"service":    "services",
	"dns server": "dns.servers",
	"rule-set":   "route.rule_set",
}

// ParseFatal extracts the fatal error from sing-box output.
// It returns nil if output contains no FATAL/ERROR line.
func ParseFatal(stage Stage, output string) *ConfigError {
	output = ansiRe.ReplaceAllString(output, "")
	var msg string
	for _, line := range strings.Split(output, "\n") {
		m := levelRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		msg = m[2]
		if m[1] == "FATAL" || m[1] == "PANIC" {
			break // FATAL wins over earlier ERROR lines
		}
	}
	if msg == "" {
		return nil
	}
	e := &ConfigError{Stage: stage, Raw: strings.TrimSpace(output)}

	if m := decodeRe.FindStringSubmatch(msg); m != nil {
		msg = m[1]
	} else if m := initRe.FindStringSubmatch(msg); m != nil {
		e.Path = fmt.Sprintf("%s[%s]", sectionByKind[m[1]], m[2])
		msg = m[3]
	} else if s, ok := strings.CutPrefix(msg, "start service: "); ok {
		msg = s
	}
	// "inbounds[0].listen_port: json: ..." or, after initialize, "tls.reality: ..."
	if m := pathRe.FindStringSubmatch(msg); m != nil && (e.Path != "" || looksLikePath(m[1])) && m[1] != "json" {
		if e.Path == "" {
			e.Path = m[1]
		} else {
			e.Path += "." + m[1]
		}
		msg = m[2]
	}
	e.Message = msg
	e.Hint = hintFor(msg)
	return e
}

// looksLikePath rejects plain words before a colon ("json", "dial tcp")
// that are not config keys.
func looksLikePath(s string) bool {
	if strings.ContainsAny(s, ".[") {
		return true
	}
	switch s {
	case "log", "dns", "ntp", "certificate", "inbounds", "outbounds", "endpoints",
		"route", "services", "experimental":
		return true
	}
	return false
}

var hints = []struct {
	re     *regexp.Regexp
	en, ru string
}{
	{regexp.MustCompile(`invalid character|unexpected end of JSON|looking for beginning`), "JSON syntax error", "синтаксическая ошибка JSON"},
	{regexp.MustCompile(`unknown field`), "this sing-box version has no such field: a typo or an outdated option", "такого поля нет в этой версии sing-box — опечатка или устаревший параметр"},
	{regexp.MustCompile(`deprecated|removed in sing-box`), "outdated config format, needs migrating to the current version", "устаревший формат конфига, нужна миграция на актуальную версию"},
	{regexp.MustCompile(`cannot unmarshal`), "wrong value type (e.g. a string instead of a number)", "у параметра неверный тип значения (например, строка вместо числа)"},
	{regexp.MustCompile(`duplicate .*tag`), "two items with the same tag", "два элемента с одинаковым тегом"},
	{regexp.MustCompile(`unknown (inbound|outbound|endpoint|service|dns server|rule-set) type`), "this sing-box build does not support the protocol", "протокол не поддерживается этой сборкой sing-box"},
	// before the tag hint: "configure tun interface: ... Element not found"
	{regexp.MustCompile(`(?i)create adapter.*already exists|open existing adapter`),
		"the TUN adapter of the previous session is still being removed by Windows; retrying",
		"Windows ещё не убрала TUN-адаптер прошлого сеанса; пробую снова"},
	{regexp.MustCompile(`(?i)wintun|configure tun|open tun`), "could not bring up the TUN interface", "не удалось поднять TUN-интерфейс"},
	{regexp.MustCompile(`(outbound|inbound|server|rule-set|detour).* not found`), "refers to a tag that is not in the config", "ссылка на тег, которого нет в конфиге"},
	{regexp.MustCompile(`illegal base64|decode (public_key|private_key|short_id)`), "the key is damaged or malformed: check the link or subscription", "ключ повреждён или в неверном формате — проверьте ссылку/подписку"},
	{regexp.MustCompile(`(?i)only one usage of each socket address|address already in use|bind: `), "the port is already used by another program", "порт уже занят другой программой"},
	{regexp.MustCompile(`(?i)access is denied|requires elevat|administrator`), "administrator rights are required", "нужны права администратора"},
	{regexp.MustCompile(`(?i)(download|fetch|initialize) rule[- ]set|rule-set.*(timeout|EOF|connect)`), "could not download a rule-set", "не удалось скачать rule-set"},
}

func hintFor(msg string) string {
	for _, h := range hints {
		if h.re.MatchString(msg) {
			return i18n.T(h.en, h.ru)
		}
	}
	return ""
}
