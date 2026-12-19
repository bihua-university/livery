//go:build e2e

package core

import (
	"os"
	"strings"

	"github.com/bihua-university/livery/internal/model"
)

func init() {
	// Automated sessions stay isolated from host binaries, host Core Service, and the public internet.
	if os.Getenv("MYGO_AUTOMATION") == "" {
		return
	}
	disableLocalBinaries = true
	disableHostService = true

	mirrorRelease := strings.TrimSpace(os.Getenv("LIVERY_E2E_MIHOMO_MIRROR_URL"))
	directRelease := strings.TrimSpace(os.Getenv("LIVERY_E2E_MIHOMO_DIRECT_URL"))
	if mirrorRelease != "" || directRelease != "" {
		overrideMihomoReleaseCandidates = func(src model.DownloadSource) []model.DownloadCandidate {
			if model.NormalizeDownloadSource(src) == model.DownloadSourceGitHub {
				if directRelease != "" {
					return []model.DownloadCandidate{{URL: directRelease, Mirror: false}}
				}
				return nil
			}
			var out []model.DownloadCandidate
			if mirrorRelease != "" {
				out = append(out, model.DownloadCandidate{URL: mirrorRelease, Mirror: true})
			}
			if directRelease != "" {
				out = append(out, model.DownloadCandidate{URL: directRelease, Mirror: false})
			}
			return out
		}
		overrideMihomoAssetCandidates = func(src model.DownloadSource, rawURL string) []model.DownloadCandidate {
			return []model.DownloadCandidate{{
				URL:    rawURL,
				Mirror: model.NormalizeDownloadSource(src) == model.DownloadSourceCN,
			}}
		}
	}

	geoMirrorBase := strings.TrimRight(strings.TrimSpace(os.Getenv("LIVERY_E2E_GEO_MIRROR_BASE")), "/")
	geoDirectBase := strings.TrimRight(strings.TrimSpace(os.Getenv("LIVERY_E2E_GEO_DIRECT_BASE")), "/")
	if geoMirrorBase != "" || geoDirectBase != "" {
		overrideGeoCandidates = func(src model.DownloadSource, fileName, _ string) []model.DownloadCandidate {
			if model.NormalizeDownloadSource(src) == model.DownloadSourceGitHub {
				if geoDirectBase != "" {
					return []model.DownloadCandidate{{URL: geoDirectBase + "/" + fileName, Mirror: false}}
				}
				return nil
			}
			var out []model.DownloadCandidate
			if geoMirrorBase != "" {
				out = append(out, model.DownloadCandidate{URL: geoMirrorBase + "/" + fileName, Mirror: true})
			}
			if geoDirectBase != "" {
				out = append(out, model.DownloadCandidate{URL: geoDirectBase + "/" + fileName, Mirror: false})
			}
			return out
		}
		overrideMihomoAssetCandidates = func(src model.DownloadSource, rawURL string) []model.DownloadCandidate {
			return []model.DownloadCandidate{{
				URL:    rawURL,
				Mirror: model.NormalizeDownloadSource(src) == model.DownloadSourceCN,
			}}
		}
	}
}
