package i18n

import (
	"errors"
	"testing"
)

func TestLanguage(t *testing.T) {
	defer Set(EN)
	Set("")
	if Lang() != EN || T("Connect", "Подключить") != "Connect" {
		t.Fatal("English must be the default")
	}
	Set(RU)
	if F("%d servers", "серверов: %d", 3) != "серверов: 3" {
		t.Fatal("Russian text expected")
	}
	base := errors.New("x")
	if err := E("wrap: %w", "обёртка: %w", base); !errors.Is(err, base) || err.Error() != "обёртка: x" {
		t.Fatalf("E: %v", err)
	}
}
