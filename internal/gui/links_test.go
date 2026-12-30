package gui

import "testing"

// Only the link the user was shown opens.
func TestOpenShown(t *testing.T) {
	for _, c := range [][2]string{{"", ""}, {"", "https://a.com"}, {"https://a.com", "https://b.com"}, {"https://a.com", ""}} {
		if err := openShown(c[0], c[1]); err == nil {
			t.Errorf("%q opened though %q was shown", c[0], c[1])
		}
	}
}
