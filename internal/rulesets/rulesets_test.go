package rulesets

import (
	"strings"
	"testing"
)

// A plain list becomes a source rule-set: one rule per kind of entry.
func TestSourceRuleSet(t *testing.T) {
	got, err := SourceRuleSet([]byte("# my list\nexample.com\n.cdn.example\nfull:a.example ; comment\nkeyword:tracker\n1.2.3.4\n10.0.0.0/8\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	for _, want := range []string{`"version": 3`, `"domain_suffix": [`, `"example.com"`, `"cdn.example"`,
		`"domain": [`, `"a.example"`, `"domain_keyword": [`, `"1.2.3.4/32"`, `"10.0.0.0/8"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in\n%s", want, s)
		}
	}
	if _, err := SourceRuleSet([]byte("<html><body>nope</body></html>")); err == nil {
		t.Error("an HTML page became a list")
	}
	if _, err := SourceRuleSet([]byte(`{"a":1}`)); err == nil {
		t.Error("JSON that is not a rule-set was taken")
	}
}
