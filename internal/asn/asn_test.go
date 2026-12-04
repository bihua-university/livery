package asn

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bihua-university/livery/internal/asn/asntest"
)

func TestLookupNamesTheNetworkFromTheDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "GeoLite2-ASN.mmdb")
	if err := os.WriteFile(path, asntest.Database(13335, "Cloudflare, Inc."), 0o644); err != nil {
		t.Fatal(err)
	}
	db := New(func() string { return path })
	defer db.Close()

	got, ok := db.Lookup("203.0.113.7")
	if !ok || got.Number != 13335 || got.Org != "Cloudflare, Inc." {
		t.Fatalf("Lookup = %+v, %v", got, ok)
	}
	if _, ok := db.Lookup("not an address"); ok {
		t.Fatal("a malformed address should find nothing")
	}

	// Closed, it opens again when asked.
	db.Close()
	if got, ok := db.Lookup("198.51.100.1"); !ok || got.Number != 13335 {
		t.Fatalf("Lookup after Close = %+v, %v", got, ok)
	}
}

func TestLookupWithoutADatabaseFindsNothing(t *testing.T) {
	dir := t.TempDir()
	path := ""
	db := New(func() string { return path })
	if _, ok := db.Lookup("203.0.113.7"); ok {
		t.Fatal("no path should find nothing")
	}
	path = filepath.Join(dir, "GeoLite2-ASN.mmdb")
	if _, ok := db.Lookup("203.0.113.7"); ok {
		t.Fatal("a missing file should find nothing")
	}

	// The file arriving later, as a geodata download does, is picked up.
	if err := os.WriteFile(path, asntest.Database(4134, "Chinanet"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := db.Lookup("203.0.113.7"); !ok || got.Number != 4134 || got.Org != "Chinanet" {
		t.Fatalf("Lookup once the file is there = %+v, %v", got, ok)
	}
	db.Close()
}
