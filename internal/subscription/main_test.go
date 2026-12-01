package subscription

import (
	"os"
	"testing"

	"hermes/internal/i18n"
)

// Assertions in this package check Russian messages.
func TestMain(m *testing.M) {
	i18n.Set(i18n.RU)
	os.Exit(m.Run())
}
