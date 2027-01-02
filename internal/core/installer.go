package core

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/bihua-university/livery/internal/model"
)

const mihomoReleaseAPIURL = "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest"

var (
	overrideMihomoReleaseCandidates func(source model.DownloadSource) []model.DownloadCandidate
	overrideMihomoAssetCandidates   func(source model.DownloadSource, rawURL string) []model.DownloadCandidate
)

// CoreDownloadOptions configures how DownloadLatest and DownloadLatestTo reach GitHub releases.
type CoreDownloadOptions struct {
	Source    model.DownloadSource
	MixedPort int
	UseProxy  bool
}

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

func defaultCoreBinaryName() string {
	targetName := "mihomo"
	if runtime.GOOS == "windows" {
		targetName += ".exe"
	}
	return targetName
}

// ResolveCoreDownloadTarget determines the destination directory and binary filename for downloading Mihomo.
// When configured is empty, it uses defaultBinDir and the default platform binary name.
// When configured points to a directory (existing dir, trailing separator, or extensionless Windows path),
// it places the default binary name inside that directory; otherwise it treats configured as a file path.
func ResolveCoreDownloadTarget(defaultBinDir, configured string) (string, string) {
	defaultName := defaultCoreBinaryName()
	raw := strings.TrimSpace(configured)
	if raw == "" {
		return defaultBinDir, defaultName
	}

	hasTrailingSep := strings.HasSuffix(raw, "/") || strings.HasSuffix(raw, "\\")
	cleaned := filepath.Clean(raw)
	if hasTrailingSep {
		return cleaned, defaultName
	}
	if st, err := os.Stat(cleaned); err == nil {
		if st.IsDir() {
			return cleaned, defaultName
		}
		return filepath.Dir(cleaned), filepath.Base(cleaned)
	}
	if runtime.GOOS == "windows" && filepath.Ext(cleaned) == "" {
		return cleaned, defaultName
	}
	return filepath.Dir(cleaned), filepath.Base(cleaned)
}

func resolveMihomoReleaseAPICandidates(source model.DownloadSource) []model.DownloadCandidate {
	if overrideMihomoReleaseCandidates != nil {
		if cands := overrideMihomoReleaseCandidates(source); len(cands) > 0 {
			return cands
		}
	}
	return model.ResolveGitHubReleaseCandidates(source, mihomoReleaseAPIURL)
}

func resolveMihomoAssetCandidates(source model.DownloadSource, rawURL string) []model.DownloadCandidate {
	if overrideMihomoAssetCandidates != nil {
		if cands := overrideMihomoAssetCandidates(source, rawURL); len(cands) > 0 {
			return cands
		}
	}
	return model.ResolveGitHubReleaseCandidates(source, rawURL)
}

// DownloadLatest downloads and extracts the latest Mihomo release binary into binDir.
func DownloadLatest(ctx context.Context, binDir string, opts CoreDownloadOptions, onProgress func(string)) (string, error) {
	return DownloadLatestTo(ctx, binDir, "", opts, onProgress)
}

// DownloadLatestTo downloads and extracts the latest Mihomo release binary into targetDir/targetName.
// If targetName is empty, the default platform binary filename is used.
// Cancellation via ctx aborts the active HTTP request immediately without attempting fallback URLs.
func DownloadLatestTo(ctx context.Context, targetDir, targetName string, opts CoreDownloadOptions, onProgress func(string)) (string, error) {
	if onProgress == nil {
		onProgress = func(string) {}
	}
	src := model.NormalizeDownloadSource(opts.Source)
	modeLabel := "CN Mirror"
	if src == model.DownloadSourceGitHub {
		modeLabel = "GitHub Direct"
	}
	onProgress(fmt.Sprintf("Querying latest Mihomo release (%s)...", modeLabel))

	directClient, proxyClient := newDownloadClients(opts.MixedPort, opts.UseProxy, 90*time.Second)
	defer directClient.CloseIdleConnections()
	if proxyClient != nil {
		defer proxyClient.CloseIdleConnections()
	}

	rel, err := fetchLatestMihomoRelease(ctx, directClient, proxyClient, resolveMihomoReleaseAPICandidates(src))
	if err != nil {
		return "", err
	}

	downloadURL, assetName := selectMihomoAsset(rel.Assets, rel.TagName)
	if downloadURL == "" {
		return "", fmt.Errorf("no mihomo release asset matching %s/%s found in %s", runtime.GOOS, runtime.GOARCH, rel.TagName)
	}

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", err
	}

	onProgress(fmt.Sprintf("Downloading %s (%s)...", assetName, modeLabel))
	archivePath, archiveSize, err := downloadArchiveWithFallback(
		ctx,
		directClient,
		proxyClient,
		resolveMihomoAssetCandidates(src, downloadURL),
		targetDir,
	)
	if err != nil {
		return "", err
	}
	defer os.Remove(archivePath)

	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	onProgress("Extracting Mihomo binary...")
	archiveTargetName := defaultCoreBinaryName()
	destName := strings.TrimSpace(targetName)
	if destName == "" {
		destName = archiveTargetName
	}
	destPath := filepath.Join(targetDir, destName)
	tmpFile, err := os.CreateTemp(targetDir, ".livery-core-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()

	switch {
	case strings.HasSuffix(assetName, ".zip"):
		err = extractFromZipFile(archivePath, archiveSize, archiveTargetName, tmpPath)
	case strings.HasSuffix(assetName, ".gz"):
		err = extractFromGzipFile(archivePath, tmpPath)
	default:
		return "", fmt.Errorf("unsupported archive format: %s", assetName)
	}
	if err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	if ctx.Err() != nil {
		_ = os.Remove(tmpPath)
		return "", ctx.Err()
	}
	RemoveReplacedBinaries(destPath)
	if err := replaceBinary(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return destPath, nil
}

// replacedBinaryMark separates a binary's path from what makes its name unique once an update
// moved it aside.
const replacedBinaryMark = ".livery-old-"

// replaceBinary moves newPath to destPath. Windows refuses to overwrite the file of a running
// program but lets it be renamed, so a binary that cannot be overwritten is moved aside, for
// RemoveReplacedBinaries to delete once it stopped. When newPath cannot take its place, the old
// binary is put back.
func replaceBinary(newPath, destPath string) error {
	err := os.Rename(newPath, destPath)
	if err == nil {
		return nil
	}
	aside := fmt.Sprintf("%s%s%d", destPath, replacedBinaryMark, time.Now().UnixNano())
	if os.Rename(destPath, aside) != nil {
		return err
	}
	if err := os.Rename(newPath, destPath); err != nil {
		return errors.Join(err, os.Rename(aside, destPath))
	}
	return nil
}

// RemoveReplacedBinaries deletes the binaries that updates of the one at destPath moved aside.
// One still running stays, for a later call.
func RemoveReplacedBinaries(destPath string) {
	dir, prefix := filepath.Dir(destPath), filepath.Base(destPath)+replacedBinaryMark
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// OriginalBinaryPath returns the path a running core was started from, given its present one:
// an update may have moved its binary aside.
func OriginalBinaryPath(path string) string {
	original, _, _ := strings.Cut(path, replacedBinaryMark)
	return original
}

type mihomoRelease struct {
	TagName string         `json:"tag_name"`
	Assets  []releaseAsset `json:"assets"`
}

func fetchLatestMihomoRelease(
	ctx context.Context,
	directClient, proxyClient *http.Client,
	candidates []model.DownloadCandidate,
) (mihomoRelease, error) {
	var lastErr error
	for _, c := range candidates {
		if ctx.Err() != nil {
			return mihomoRelease{}, ctx.Err()
		}
		rel, err := fetchMihomoReleaseFromURL(ctx, clientForCandidate(c, directClient, proxyClient), c.URL)
		if err == nil {
			return rel, nil
		}
		if ctx.Err() != nil {
			return mihomoRelease{}, ctx.Err()
		}
		lastErr = err
	}
	if lastErr == nil {
		return mihomoRelease{}, errors.New("no release API URL configured")
	}
	return mihomoRelease{}, lastErr
}

func fetchMihomoReleaseFromURL(ctx context.Context, client *http.Client, apiURL string) (mihomoRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return mihomoRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Livery")

	resp, err := client.Do(req)
	if err != nil {
		return mihomoRelease{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return mihomoRelease{}, fmt.Errorf("release API returned HTTP %d", resp.StatusCode)
	}

	var rel mihomoRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return mihomoRelease{}, err
	}
	return rel, nil
}

func downloadArchiveWithFallback(
	ctx context.Context,
	directClient, proxyClient *http.Client,
	candidates []model.DownloadCandidate,
	targetDir string,
) (string, int64, error) {
	var lastErr error
	for _, c := range candidates {
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		path, size, err := downloadArchiveFromURL(ctx, clientForCandidate(c, directClient, proxyClient), c.URL, targetDir)
		if err == nil {
			return path, size, nil
		}
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		lastErr = err
	}
	if lastErr == nil {
		return "", 0, errors.New("no release asset URL configured")
	}
	return "", 0, lastErr
}

func downloadArchiveFromURL(ctx context.Context, client *http.Client, downloadURL, targetDir string) (string, int64, error) {
	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return "", 0, err
	}
	dlReq.Header.Set("User-Agent", "Livery")
	dlResp, err := client.Do(dlReq)
	if err != nil {
		return "", 0, err
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("download failed with HTTP %d", dlResp.StatusCode)
	}

	archiveFile, err := os.CreateTemp(targetDir, "livery-archive-*")
	if err != nil {
		return "", 0, err
	}
	archivePath := archiveFile.Name()
	archiveSize, copyErr := io.Copy(archiveFile, io.LimitReader(dlResp.Body, 128<<20))
	closeErr := archiveFile.Close()
	if copyErr != nil {
		_ = os.Remove(archivePath)
		return "", 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(archivePath)
		return "", 0, closeErr
	}
	if ctx.Err() != nil {
		_ = os.Remove(archivePath)
		return "", 0, ctx.Err()
	}
	return archivePath, archiveSize, nil
}

func selectMihomoAsset(assets []releaseAsset, tagName string) (string, string) {
	prefix := fmt.Sprintf("mihomo-%s-%s-", runtime.GOOS, runtime.GOARCH)
	bestScore := -1
	var bestURL, bestName string

	for _, a := range assets {
		if !strings.HasPrefix(a.Name, prefix) {
			continue
		}
		if !strings.HasSuffix(a.Name, ".zip") && !strings.HasSuffix(a.Name, ".gz") {
			continue
		}
		rest := strings.TrimPrefix(a.Name, prefix)
		if strings.Contains(strings.ToLower(rest), "alpha") {
			continue
		}
		score := 20
		switch {
		case tagName != "" && strings.HasPrefix(rest, tagName+"."):
			score = 100
		case strings.HasPrefix(rest, "compatible-"):
			score = 80
		case !strings.Contains(rest, "go120") && !strings.Contains(rest, "go122") &&
			!strings.HasPrefix(rest, "v1-") && !strings.HasPrefix(rest, "v2-") && !strings.HasPrefix(rest, "v3-"):
			score = 60
		}
		if runtime.GOOS == "windows" && strings.HasSuffix(a.Name, ".zip") {
			score += 10
		}
		if score > bestScore {
			bestScore = score
			bestURL = a.BrowserDownloadURL
			bestName = a.Name
		}
	}
	return bestURL, bestName
}

func writeStreamToFile(r io.Reader, destPath string, limit int64) error {
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, io.LimitReader(r, limit))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func extractFromZipFile(archivePath string, size int64, target, destPath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	zr, err := zip.NewReader(f, size)
	if err != nil {
		return err
	}
	for _, entry := range zr.File {
		if filepath.Base(entry.Name) == target {
			rc, err := entry.Open()
			if err != nil {
				return err
			}
			defer rc.Close()
			return writeStreamToFile(rc, destPath, 256<<20)
		}
	}
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		base := strings.ToLower(filepath.Base(entry.Name))
		if strings.HasPrefix(base, "mihomo") && (runtime.GOOS != "windows" || strings.HasSuffix(base, ".exe")) {
			rc, err := entry.Open()
			if err != nil {
				return err
			}
			defer rc.Close()
			return writeStreamToFile(rc, destPath, 256<<20)
		}
	}
	return errors.New("Mihomo binary not found inside zip archive")
}

func extractFromGzipFile(archivePath, destPath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	return writeStreamToFile(gz, destPath, 256<<20)
}
