package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.0.1", "1.0.0", true},
		{"1.10.0", "1.9.9", true},
		{"2.0.0", "1.99.99", true},
		{"1.0.0", "1.0.0", false},
		{"1.0.0", "1.0.1", false},
		{"1.0", "0.9.0", false},
		{"v1.0.1", "1.0.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
	if Code("1.0.0") != 10000 || Code("1.2.3") != 10203 || Code("x") != 0 {
		t.Error("Code")
	}
}

func TestLatestAndDownload(t *testing.T) {
	body := []byte("the new hermes")
	sum := sha256.Sum256(body)
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/repos/"+Repo+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"v1.2.3","html_url":"https://example.com/r","body":"notes",
			"assets":[{"name":"Hermes-1.2.3.zip","browser_download_url":"%s/f","size":%d,"digest":"sha256:%s"},
			          {"name":"bad.zip","browser_download_url":"%s/f","size":%d,"digest":"sha256:%064d"}]}`,
			srv.URL, len(body), hex.EncodeToString(sum[:]), srv.URL, len(body), 0)
	})
	mux.HandleFunc("/f", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) })
	srv = httptest.NewServer(mux)
	defer srv.Close()
	API = srv.URL

	r, err := Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != "1.2.3" || r.Page != "https://example.com/r" || len(r.Assets) != 2 {
		t.Fatalf("%+v", r)
	}
	a := r.Asset(AssetWindows(r.Version))
	if a == nil {
		t.Fatal("no asset")
	}
	dir := t.TempDir()
	last := 0
	if err := Download(context.Background(), a, filepath.Join(dir, "ok"), func(p int) { last = p }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "ok")); string(got) != string(body) || last != 100 {
		t.Fatalf("%q %d", got, last)
	}
	// a wrong checksum: nothing is kept
	if err := Download(context.Background(), r.Asset("bad.zip"), filepath.Join(dir, "bad"), nil); err == nil {
		t.Fatal("damaged file accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "bad")); !os.IsNotExist(err) {
		t.Fatal("damaged file left behind")
	}
}
