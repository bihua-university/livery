package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bihua-university/livery/internal/model"
)

const (
	singGeoIPURL   = "https://github.com/SagerNet/sing-geoip/releases/latest/download/geoip.db"
	singGeoSiteURL = "https://github.com/SagerNet/sing-geosite/releases/latest/download/geosite.db"
)

// GeoDataDir returns the default directory where GeoIP/GeoSite databases are stored for coreType.
func GeoDataDir(coreType model.CoreType, dataDir string) string {
	if model.NormalizeCoreType(coreType) == model.CoreSingBox {
		return dataDir
	}
	return filepath.Join(dataDir, "mihomo")
}

// ResolveGeoDataDir returns customDir when non-empty, otherwise falling back to GeoDataDir(coreType, dataDir).
func ResolveGeoDataDir(coreType model.CoreType, dataDir, customDir string) string {
	trimmed := strings.TrimSpace(customDir)
	if trimmed != "" {
		return filepath.Clean(trimmed)
	}
	return GeoDataDir(coreType, dataDir)
}

// EffectiveGeoDataDir resolves the active GeoIP/GeoSite directory from settings and dataDir.
func EffectiveGeoDataDir(settings model.AppSettings, dataDir string) string {
	return ResolveGeoDataDir(settings.CoreType, dataDir, settings.GeoDataDir)
}

type geoTarget struct {
	name string
	urls []string
}

func geoTargetsForSettings(settings model.AppSettings) []geoTarget {
	ct := model.NormalizeCoreType(settings.CoreType)
	src := model.NormalizeGeoSource(settings.GeoSource)
	if ct == model.CoreSingBox {
		return []geoTarget{
			{name: "geoip.db", urls: model.ResolveGeoURLs(src, singGeoIPURL)},
			{name: "geosite.db", urls: model.ResolveGeoURLs(src, singGeoSiteURL)},
		}
	}

	mmdbName := "geoip.metadb"
	mmdbURL := strings.TrimSpace(settings.MMDBURL)
	if mmdbURL == "" {
		mmdbURL = model.DefaultMMDBURL
	}
	if strings.HasSuffix(strings.ToLower(mmdbURL), "country.mmdb") {
		mmdbName = "Country.mmdb"
	}

	geoipURL := strings.TrimSpace(settings.GeoIPURL)
	if geoipURL == "" {
		geoipURL = model.DefaultGeoIPURL
	}
	geositeURL := strings.TrimSpace(settings.GeoSiteURL)
	if geositeURL == "" {
		geositeURL = model.DefaultGeoSiteURL
	}
	return []geoTarget{
		{name: mmdbName, urls: model.ResolveGeoURLs(src, mmdbURL)},
		{name: "geoip.dat", urls: model.ResolveGeoURLs(src, geoipURL)},
		{name: "geosite.dat", urls: model.ResolveGeoURLs(src, geositeURL)},
		asnTarget(settings),
	}
}

// asnTarget is the ASN database, which Mihomo's geodata includes and the exit map reads.
func asnTarget(settings model.AppSettings) geoTarget {
	raw := cmp.Or(strings.TrimSpace(settings.ASNURL), model.DefaultASNURL)
	return geoTarget{
		name: "GeoLite2-ASN.mmdb",
		urls: model.ResolveGeoURLs(settings.GeoSource, raw),
	}
}

func startupGeoTargetsForSettings(settings model.AppSettings) []geoTarget {
	if model.NormalizeCoreType(settings.CoreType) != model.CoreMihomo {
		return nil
	}
	all := geoTargetsForSettings(settings)
	if len(all) == 0 {
		return nil
	}
	// Mihomo always requires the MMDB database on startup, and geoip/geosite .dat when geodata-mode is enabled.
	out := []geoTarget{all[0]}
	if settings.GeoDataMode && len(all) >= 3 {
		out = append(out, all[1], all[2])
	}
	return out
}

// findGeoFile looks for the geodata file name in the effective GeoData directory, then the
// core's default one, which a custom directory falls back to for compatibility.
func findGeoFile(settings model.AppSettings, dataDir, name string) (string, os.FileInfo, bool) {
	primaryDir := EffectiveGeoDataDir(settings, dataDir)
	defaultDir := GeoDataDir(settings.CoreType, dataDir)
	for _, dir := range []string{primaryDir, defaultDir} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, info, true
		}
		if primaryDir == defaultDir {
			break
		}
	}
	return filepath.Join(primaryDir, name), nil, false
}

// InspectGeoFiles checks local GeoIP/GeoSite database files in the configured directory,
// falling back to the default core GeoData directory for compatibility when a custom directory is set.
func InspectGeoFiles(settings model.AppSettings, dataDir string) []model.GeoFileStatus {
	targets := geoTargetsForSettings(settings)
	out := make([]model.GeoFileStatus, 0, len(targets))
	for _, t := range targets {
		path, info, ok := findGeoFile(settings, dataDir, t.name)
		st := model.GeoFileStatus{Name: t.name, Path: path, Exists: ok}
		if ok {
			st.Size, st.UpdatedAt = info.Size(), info.ModTime()
		}
		out = append(out, st)
	}
	return out
}

// DownloadGeoDatabases downloads GeoIP/GeoSite databases atomically into the effective GeoData directory.
func DownloadGeoDatabases(ctx context.Context, settings model.AppSettings, dataDir string, useProxy bool, onProgress func(string)) ([]model.GeoFileStatus, error) {
	if onProgress == nil {
		onProgress = func(string) {}
	}
	dir := EffectiveGeoDataDir(settings, dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	client := geoClient(settings, useProxy)
	defer client.CloseIdleConnections()

	targets := geoTargetsForSettings(settings)
	var errs []string
	downloaded := 0
	for i, t := range targets {
		if len(t.urls) == 0 {
			continue
		}
		onProgress(fmt.Sprintf("(%d/%d) Downloading %s...", i+1, len(targets), t.name))
		dest := filepath.Join(dir, t.name)
		if err := downloadFileWithFallback(ctx, client, t.urls, dest); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", t.name, err))
			continue
		}
		downloaded++
	}

	files := InspectGeoFiles(settings, dataDir)
	if downloaded == 0 && len(errs) > 0 {
		return files, errors.New(strings.Join(errs, "; "))
	}
	if len(errs) > 0 {
		return files, fmt.Errorf("partial update (%d/%d): %s", downloaded, len(targets), strings.Join(errs, "; "))
	}
	return files, nil
}

// EnsureStartupGeoDatabases pre-fetches missing GeoIP/GeoSite databases required for core startup
// using the configured mirror source with automatic GitHub fallback. It performs no network I/O
// when all required files are already present on disk.
func EnsureStartupGeoDatabases(ctx context.Context, settings model.AppSettings, dataDir string, onProgress func(string)) (bool, error) {
	if onProgress == nil {
		onProgress = func(string) {}
	}
	required := startupGeoTargetsForSettings(settings)
	var missing []geoTarget
	for _, t := range required {
		if _, _, ok := findGeoFile(settings, dataDir, t.name); !ok && len(t.urls) > 0 {
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		return false, nil
	}

	dir := EffectiveGeoDataDir(settings, dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	client := geoClient(settings, false)
	defer client.CloseIdleConnections()

	var errs []string
	downloaded := 0
	for i, t := range missing {
		onProgress(fmt.Sprintf("Preparing GeoData (%d/%d): %s", i+1, len(missing), t.name))
		dest := filepath.Join(dir, t.name)
		if err := downloadFileWithFallback(ctx, client, t.urls, dest); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", t.name, err))
			continue
		}
		downloaded++
	}
	if len(errs) > 0 {
		return downloaded > 0, errors.New(strings.Join(errs, "; "))
	}
	return downloaded > 0, nil
}

// ASNDatabasePath returns where the ASN database is, "" while it is not there, looking where
// InspectGeoFiles does. The exit map reads it whichever the core, though only Mihomo's geodata
// updates bring it.
func ASNDatabasePath(settings model.AppSettings, dataDir string) string {
	if path, _, ok := findGeoFile(settings, dataDir, asnTarget(settings).name); ok {
		return path
	}
	return ""
}

// DownloadASNDatabase downloads the ASN database alone, from settings.ASNURL, atomically into the
// effective GeoData directory, through the mixed port when useProxy, and returns where it is.
func DownloadASNDatabase(ctx context.Context, settings model.AppSettings, dataDir string, useProxy bool) (string, error) {
	dir := EffectiveGeoDataDir(settings, dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	client := geoClient(settings, useProxy)
	defer client.CloseIdleConnections()
	target := asnTarget(settings)
	path := filepath.Join(dir, target.name)
	if err := downloadFileWithFallback(ctx, client, target.urls, path); err != nil {
		return "", err
	}
	return path, nil
}

// geoClient downloads geodata directly, or through the mixed port when useProxy.
func geoClient(settings model.AppSettings, useProxy bool) *http.Client {
	tr := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	}
	if useProxy && settings.MixedPort > 0 {
		if pu, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", settings.MixedPort)); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{Transport: tr, Timeout: 60 * time.Second}
}

func downloadFileWithFallback(ctx context.Context, client *http.Client, urls []string, destPath string) error {
	var lastErr error
	for _, rawURL := range urls {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := downloadFileAtomic(ctx, client, rawURL, destPath)
		if err == nil {
			return nil
		}
		lastErr = err
	}
	if lastErr == nil {
		return errors.New("no download URL configured")
	}
	return lastErr
}

func downloadFileAtomic(ctx context.Context, client *http.Client, rawURL, destPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Livery")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	tmpPath := destPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, io.LimitReader(resp.Body, 256<<20))
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
