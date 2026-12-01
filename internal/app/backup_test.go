package app

import (
	"strings"
	"testing"

	"hermes/internal/i18n"
)

// The settings file goes out and back in: servers keep their links, chains
// and routing come along; links of one server or of all can be copied.
func TestBackupRoundTrip(t *testing.T) {
	defer i18n.Set(i18n.RU) // the file brings its language; other tests check Russian
	s := newService(t, t.TempDir())
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic", "vless_grpc", "hy2_hopping")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain(chainOf("gRPC", "Germany")); err != nil {
		t.Fatal(err)
	}
	one, err := s.ShareLinks(manualID, "Germany")
	if err != nil || !strings.HasPrefix(one, "hy2://") || !strings.HasSuffix(one, "#Germany") {
		t.Fatalf("one link %q %v", one, err)
	}
	if all, _ := s.ShareLinks(manualID, ""); strings.Count(all, "\n") != 2 {
		t.Fatalf("all links %q", all)
	}
	file := s.ExportAll()

	d := newService(t, t.TempDir())
	if err := d.ImportAll(file); err != nil {
		t.Fatal(err)
	}
	if len(d.p.Subs) != 1 || len(d.p.Subs[0].Result.Nodes) != 3 || len(d.p.Chains) != 1 || len(d.p.Profiles) == 0 {
		t.Fatalf("imported %+v chains %v", d.p.Subs, d.p.Chains)
	}
	if again, _ := d.ShareLinks(manualID, "Germany"); again != one {
		t.Fatalf("link after import %q, was %q", again, one)
	}
	if err := d.ImportAll(`{"x":1}`); err == nil {
		t.Fatal("imported a file that is not Hermes'")
	}
}
