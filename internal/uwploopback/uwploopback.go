package uwploopback

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
)

// ErrUnsupported indicates the host OS does not support Windows AppContainer loopback exemptions.
var ErrUnsupported = errors.New("UWP loopback exemption is only supported on Windows")

// ErrCanceled indicates the user dismissed the Windows UAC elevation prompt.
var ErrCanceled = errors.New("administrator approval canceled")

// AppContainer describes an installed Windows UWP / AppContainer package and whether
// it is currently exempted from loopback network isolation.
type AppContainer struct {
	SID         string `json:"sid"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Description string `json:"description,omitempty"`
	PackageName string `json:"package_name,omitempty"`
	Exempt      bool   `json:"exempt"`
}

// Changes represents explicit SID additions and removals relative to the host's
// current loopback exemption configuration so non-enumerated system exemptions are preserved.
type Changes struct {
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// Empty reports whether no additions or removals are requested.
func (c Changes) Empty() bool {
	return len(c.Add) == 0 && len(c.Remove) == 0
}

// Backend abstracts host UWP loopback operations for UI testing and platform isolation.
type Backend interface {
	Supported() bool
	IsElevated() bool
	List() ([]AppContainer, error)
	Apply(ctx context.Context, changes Changes) error
}

type hostBackend struct{}

// DefaultBackend returns the host OS backend.
func DefaultBackend() Backend { return hostBackend{} }

func (hostBackend) Supported() bool                              { return Supported() }
func (hostBackend) IsElevated() bool                             { return IsElevated() }
func (hostBackend) List() ([]AppContainer, error)                { return List() }
func (hostBackend) Apply(ctx context.Context, ch Changes) error  { return Apply(ctx, ch) }

// NormalizeSID returns the canonical uppercase trimmed form of a Windows SID string.
func NormalizeSID(sid string) string {
	return strings.ToUpper(strings.TrimSpace(sid))
}

// IsAppContainerSID reports whether sid looks like a Windows AppContainer SID (S-1-15-2-...).
func IsAppContainerSID(sid string) bool {
	norm := NormalizeSID(sid)
	if !strings.HasPrefix(norm, "S-1-15-2-") {
		return false
	}
	rest := strings.TrimPrefix(norm, "S-1-15-2-")
	if rest == "" {
		return false
	}
	for part := range strings.SplitSeq(rest, "-") {
		if part == "" {
			return false
		}
		for i := range len(part) {
			if part[i] < '0' || part[i] > '9' {
				return false
			}
		}
	}
	return true
}

// MergeExemptSIDs applies changes on top of existing SIDs while preserving any
// existing entries not listed in changes.Remove, deduplicating case-insensitively.
func MergeExemptSIDs(existing []string, changes Changes) []string {
	removeSet := make(map[string]struct{}, len(changes.Remove))
	for _, sid := range changes.Remove {
		if norm := NormalizeSID(sid); norm != "" {
			removeSet[norm] = struct{}{}
		}
	}

	seen := make(map[string]struct{}, len(existing)+len(changes.Add))
	out := make([]string, 0, len(existing)+len(changes.Add))

	for _, sid := range existing {
		norm := NormalizeSID(sid)
		if norm == "" {
			continue
		}
		if _, drop := removeSet[norm]; drop {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	for _, sid := range changes.Add {
		norm := NormalizeSID(sid)
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

// DiffApps computes the exact additions and removals needed to transition apps
// from their loaded Exempt state to desired (keyed by SID).
func DiffApps(apps []AppContainer, desired map[string]bool) Changes {
	var ch Changes
	for _, app := range apps {
		want := desired[app.SID]
		if want && !app.Exempt {
			ch.Add = append(ch.Add, app.SID)
		} else if !want && app.Exempt {
			ch.Remove = append(ch.Remove, app.SID)
		}
	}
	return ch
}

// sortContainers orders AppContainers with currently exempted apps first, normal named
// apps next, and raw GUID-named internal packages last, alphabetically within each group.
func sortContainers(items []AppContainer) {
	slices.SortFunc(items, func(a, b AppContainer) int {
		if a.Exempt != b.Exempt {
			if a.Exempt {
				return -1
			}
			return 1
		}
		aGUID, bGUID := looksLikeGUIDPrefix(a.DisplayName), looksLikeGUIDPrefix(b.DisplayName)
		if aGUID != bGUID {
			if aGUID {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)); c != 0 {
			return c
		}
		if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.SID, b.SID)
	})
}

func looksLikeGUIDPrefix(s string) bool {
	if len(s) < 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	for i := range 36 {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// fallbackDisplayName produces a readable fallback when Windows returns an empty or
// unresolved indirect display name string.
func fallbackDisplayName(resolved, containerName string) string {
	d := strings.TrimSpace(resolved)
	if d != "" && !strings.HasPrefix(d, "@") {
		return d
	}
	name := strings.TrimSpace(containerName)
	if name == "" {
		return d
	}
	// Strip the trailing 13-character PublisherId suffix (_xxxxxxxxxxxxx) from package family names
	// when falling back to AppContainerName so the primary label stays concise.
	if idx := strings.LastIndex(name, "_"); idx > 0 && len(name)-idx-1 == 13 {
		return name[:idx]
	}
	return name
}
