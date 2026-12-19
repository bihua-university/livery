package core

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/bihua-university/livery/internal/model"
)

func TestDownloadASNDatabaseFetchesOnlyThatFile(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		_, _ = w.Write([]byte("asn database"))
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	settings := model.DefaultSettings()
	settings.ASNURL = srv.URL + "/GeoLite2-ASN.mmdb"
	if got := ASNDatabasePath(settings, dataDir); got != "" {
		t.Fatalf("found %q before any download", got)
	}
	asked = nil
	path, err := DownloadASNDatabase(t.Context(), settings, dataDir, false)
	if err != nil {
		t.Fatalf("DownloadASNDatabase: %v", err)
	}
	if len(asked) != 1 || asked[0] != "/GeoLite2-ASN.mmdb" {
		t.Fatalf("asked for %q, want the ASN database alone", asked)
	}
	if want := filepath.Join(EffectiveGeoDataDir(settings, dataDir), "GeoLite2-ASN.mmdb"); path != want {
		t.Fatalf("saved to %q, want the GeoData directory's %q", path, want)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "asn database" {
		t.Fatalf("saved %q, %v", b, err)
	}
	if got := ASNDatabasePath(settings, dataDir); got != path {
		t.Fatalf("ASNDatabasePath = %q, want %q", got, path)
	}
}

func TestASNDatabasePathFallsBackToTheDefaultGeoDataDirectory(t *testing.T) {
	dataDir := t.TempDir()
	settings := model.DefaultSettings()
	def := filepath.Join(GeoDataDir(dataDir), "GeoLite2-ASN.mmdb")
	_ = os.MkdirAll(filepath.Dir(def), 0o755)
	if err := os.WriteFile(def, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	settings.GeoDataDir = filepath.Join(dataDir, "custom")
	if got := ASNDatabasePath(settings, dataDir); got != def {
		t.Fatalf("ASNDatabasePath = %q, want the default directory's %q", got, def)
	}
}
