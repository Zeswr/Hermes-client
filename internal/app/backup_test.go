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

// The device ID returns with a file of this system, not with a phone's or
// an older one; the settings around it don't lose the device's.
func TestBackupDevice(t *testing.T) {
	defer i18n.Set(i18n.RU)
	s := newService(t, t.TempDir())
	id := s.p.DeviceID
	if id == "" {
		t.Fatal("no ID on the first start")
	}
	if err := s.SetDevice(false, "My PC"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSubSettings(true, 60, false, ""); err != nil {
		t.Fatal(err)
	}
	file := s.ExportAll()
	load := func(file string) *Service {
		d := newService(t, t.TempDir())
		if err := d.SetDevice(false, "Other"); err != nil {
			t.Fatal(err)
		}
		if err := d.ImportAll(file); err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := load(file); d.p.DeviceID != id || !d.p.SubSettings.HideDevice || d.p.SubSettings.DeviceModel != "My PC" {
		t.Errorf("own file: %q %+v", d.p.DeviceID, d.p.SubSettings)
	}
	phone := strings.Replace(file, `"os": "windows"`, `"os": "android"`, 1)
	if phone == file {
		t.Fatal("no device in the file")
	}
	if d := load(phone); d.p.DeviceID == id || d.p.DeviceID == "" || d.p.SubSettings.DeviceModel != "Other" {
		t.Errorf("a phone's file: %q %+v", d.p.DeviceID, d.p.SubSettings)
	}
	if d := load(`{"hermes_backup":1,"subs":[],"sub_settings":{"minutes":60}}`); d.p.DeviceID == "" ||
		!d.p.SubSettings.HideDevice || d.p.SubSettings.DeviceModel != "Other" {
		t.Errorf("an older file: %q %+v", d.p.DeviceID, d.p.SubSettings)
	}
}

// A refresh keeps the last ping of the servers that are still there.
func TestRefreshKeepsPing(t *testing.T) {
	s := newService(t, t.TempDir())
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic", "vless_grpc")); err != nil {
		t.Fatal(err)
	}
	sub := s.p.sub(manualID)
	s.delays[nodeKey(manualID, "gRPC")] = 50
	s.delays[nodeKey(manualID, "Germany")] = 60
	r := *sub.Result
	for i, n := range r.Nodes {
		if n.Tag == "gRPC" {
			r.Nodes = r.Nodes[i : i+1]
		}
	}
	if _, err := s.setSubResultLocked(sub, &r); err != nil {
		t.Fatal(err)
	}
	if s.delays[nodeKey(manualID, "gRPC")] != 50 || s.delays[nodeKey(manualID, "Germany")] != 0 {
		t.Fatalf("after a refresh: %v", s.delays)
	}
}
