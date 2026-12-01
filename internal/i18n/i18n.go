// Package i18n picks between English and Russian text.
//
// Messages are written in place as pairs, T("Connected", "Подключено"), so
// each one stays readable where it is used. The language is process-wide:
// the GUI sets it from the user's setting; English is the default.
package i18n

import (
	"fmt"
	"sync/atomic"
)

const (
	EN = "en"
	RU = "ru"
)

var ru atomic.Bool

// Set switches the language; anything but "ru" means English.
func Set(lang string) { ru.Store(lang == RU) }

func Lang() string {
	if ru.Load() {
		return RU
	}
	return EN
}

// T returns the text for the current language.
func T(en, ruText string) string {
	if ru.Load() {
		return ruText
	}
	return en
}

// F formats the text for the current language.
func F(en, ruText string, a ...any) string { return fmt.Sprintf(T(en, ruText), a...) }

// E is fmt.Errorf for the current language (%w works).
func E(en, ruText string, a ...any) error { return fmt.Errorf(T(en, ruText), a...) }
