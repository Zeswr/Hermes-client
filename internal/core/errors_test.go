package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hermes/internal/i18n"
)

// Fixtures in testdata/fatal are real sing-box 1.14.1 outputs.
func TestParseFatal(t *testing.T) {
	cases := []struct {
		file    string
		stage   Stage
		path    string
		message string
		hint    string
	}{
		{"outbound_bad_key_color.txt", StageCheck, "outbounds[4]",
			"decode public_key: illegal base64 data at input byte 0",
			"ключ повреждён или в неверном формате — проверьте ссылку/подписку"},
		{"wrong_type.txt", StageCheck, "inbounds[0].listen_port",
			"json: cannot unmarshal string into Go struct field HTTPMixedInboundOptions.ListenOptions.listen_port of type uint16",
			"у параметра неверный тип значения (например, строка вместо числа)"},
		{"duplicate_tag.txt", StageCheck, "",
			"duplicate inbound tag: a", "два элемента с одинаковым тегом"},
		{"bad_json.txt", StageCheck, "",
			"invalid character 'b' looking for beginning of object key string: row 1, column 2",
			"синтаксическая ошибка JSON"},
		{"legacy_inbound.txt", StageCheck, "inbounds[0]",
			"legacy inbound fields are deprecated in sing-box 1.11.0 and removed in sing-box 1.13.0, checkout migration: https://sing-box.sagernet.org/migration/#migrate-legacy-inbound-fields-to-rule-actions",
			"устаревший формат конфига, нужна миграция на актуальную версию"},
		{"unknown_field.txt", StageCheck, "route.rules[0].outbond",
			`json: unknown field "outbond"`,
			"такого поля нет в этой версии sing-box — опечатка или устаревший параметр"},
		{"unknown_field_stdin.txt", StageCheck, "route.rules[0].outbond",
			`json: unknown field "outbond"`,
			"такого поля нет в этой версии sing-box — опечатка или устаревший параметр"},
		{"unknown_type.txt", StageCheck, "outbounds[0]",
			"unknown outbound type: hysteria3", "протокол не поддерживается этой сборкой sing-box"},
		{"start_default_outbound.txt", StageStart, "",
			"default outbound not found: nope", "ссылка на тег, которого нет в конфиге"},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "fatal", c.file))
			if err != nil {
				t.Fatal(err)
			}
			e := ParseFatal(c.stage, string(raw))
			if e == nil {
				t.Fatal("ParseFatal returned nil")
			}
			if e.Path != c.path {
				t.Errorf("Path = %q, want %q", e.Path, c.path)
			}
			if e.Message != c.message {
				t.Errorf("Message = %q, want %q", e.Message, c.message)
			}
			if e.Hint != c.hint {
				t.Errorf("Hint = %q, want %q", e.Hint, c.hint)
			}
			if e.Stage != c.stage || e.Raw == "" {
				t.Errorf("Stage = %q, Raw empty = %v", e.Stage, e.Raw == "")
			}
		})
	}
}

func TestParseFatalNoError(t *testing.T) {
	if e := ParseFatal(StageStart, "INFO[0000] sing-box started (0.11s)\n"); e != nil {
		t.Fatalf("got %v", e)
	}
}

func TestReadyAddr(t *testing.T) {
	cases := map[string]string{
		`{"inbounds":[{"type":"tun"},{"type":"mixed","listen":"127.0.0.1","listen_port":65080}]}`:              "127.0.0.1:65080",
		`{"inbounds":[{"type":"socks","listen":"0.0.0.0","listen_port":1080}]}`:                                "127.0.0.1:1080",
		`{"inbounds":[{"type":"tun"}],"experimental":{"clash_api":{"external_controller":"127.0.0.1:65090"}}}`: "127.0.0.1:65090",
		`{"inbounds":[{"type":"tun"}]}`: "",
		`not json`:                      "",
	}
	for in, want := range cases {
		if got := ReadyAddr([]byte(in)); got != want {
			t.Errorf("ReadyAddr(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestRing(t *testing.T) {
	r := newRing(3)
	for _, s := range []string{"a", "b", "c", "d"} {
		r.add(s)
	}
	got := r.tail(0)
	if len(got) != 3 || got[0] != "b" || got[2] != "d" {
		t.Fatalf("tail = %v", got)
	}
	if got := r.tail(1); got[0] != "d" {
		t.Fatalf("tail(1) = %v", got)
	}
}

func TestParseFatalEnglish(t *testing.T) {
	i18n.Set(i18n.EN)
	defer i18n.Set(i18n.RU)
	e := ParseFatal(StageCheck, "FATAL[0000] decode config at C:/x.json: route.rules[0].outbond: json: unknown field \"outbond\"\n")
	if e.Hint != "this sing-box version has no such field: a typo or an outdated option" ||
		e.Error() != `config check failed at route.rules[0].outbond: json: unknown field "outbond" — this sing-box version has no such field: a typo or an outdated option` {
		t.Fatalf("got %q / %q", e.Hint, e.Error())
	}
}

// A leftover TUN adapter after logon: the message ends in "not found", which
// must not read as a missing tag.
func TestHintLeftoverAdapter(t *testing.T) {
	out := "FATAL[0000] start service: start inbound/tun[tun-in]: configure tun interface: " +
		"(create adapter: Cannot create a file when that file already exists. | open existing adapter: Element not found.)"
	e := ParseFatal(StageStart, out)
	if e == nil || !strings.Contains(e.Hint, "TUN") || strings.Contains(e.Hint, "тег") {
		t.Fatalf("%+v", e)
	}
}
