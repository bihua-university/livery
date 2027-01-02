package profile

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/bihua-university/livery/internal/model"
)

// Manager handles persistent storage for AppSettings, Profiles, and compiled runtime config.
type Manager struct {
	mu       sync.RWMutex
	dataDir  string
	settings model.AppSettings
	profiles []model.Profile

	// probe is the exit probe's entry (exit_probe.go).
	probe              model.ExitProbe
	scriptLog          ScriptLogFunc
	effectiveMixedPort func(model.AppSettings) int
}

// SetEffectiveMixedPortProvider configures a callback returning the active compiled mixed-port
// (which may differ from AppSettings.MixedPort when an extension script overrides it).
func (m *Manager) SetEffectiveMixedPortProvider(fn func(model.AppSettings) int) {
	m.mu.Lock()
	m.effectiveMixedPort = fn
	m.mu.Unlock()
}

func (m *Manager) resolveProxyMixedPort(s model.AppSettings) int {
	m.mu.RLock()
	fn := m.effectiveMixedPort
	m.mu.RUnlock()
	if fn != nil {
		if p := fn(s); p > 0 && p <= 65535 {
			return p
		}
	}
	return s.MixedPort
}

// NewManager initializes the data directories and loads saved settings and profiles.
func NewManager(dataDir string) (*Manager, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "profiles"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "bin"), 0o755); err != nil {
		return nil, err
	}
	m := &Manager{
		dataDir:  dataDir,
		settings: model.DefaultSettings(),
	}
	_ = m.loadSettings()
	_ = m.loadProfiles()
	m.probe = loadExitProbe(dataDir)
	if len(m.profiles) == 0 {
		p, err := m.CreateBlank("Default Profile")
		if err == nil {
			m.settings.ActiveProfileID = p.ID
			_ = m.SaveSettings(m.settings)
		}
	} else {
		foundActive := false
		for _, p := range m.profiles {
			if p.ID == m.settings.ActiveProfileID {
				foundActive = true
				break
			}
		}
		if !foundActive {
			m.settings.ActiveProfileID = m.profiles[0].ID
			_ = m.SaveSettings(m.settings)
		}
	}
	return m, nil
}

// SetScriptLogger registers a callback receiving console.* output from extension scripts.
func (m *Manager) SetScriptLogger(fn ScriptLogFunc) {
	m.mu.Lock()
	m.scriptLog = fn
	m.mu.Unlock()
}

// GlobalScriptPath returns the managed Global Script file path.
func (m *Manager) GlobalScriptPath() string {
	return filepath.Join(m.dataDir, "global_script.js")
}

// ProfileScriptPath returns the managed Profile Script file path for profile id.
func (m *Manager) ProfileScriptPath(id string) string {
	return filepath.Join(m.dataDir, "scripts", id+".js")
}

// ReadGlobalScript returns the managed Global Script text, or empty string if not created yet.
func (m *Manager) ReadGlobalScript() (string, error) {
	return readOptionalScript(m.GlobalScriptPath())
}

// WriteGlobalScript saves the managed Global Script atomically.
func (m *Manager) WriteGlobalScript(content string) error {
	return writeAtomic(m.GlobalScriptPath(), []byte(content))
}

// ReadProfileScript returns the managed Profile Script text for profile id, or empty string if absent.
func (m *Manager) ReadProfileScript(id string) (string, error) {
	if _, ok := m.byID(id); !ok {
		return "", fmt.Errorf("profile %q not found", id)
	}
	return readOptionalScript(m.ProfileScriptPath(id))
}

// WriteProfileScript saves the managed Profile Script for profile id atomically.
func (m *Manager) WriteProfileScript(id, content string) error {
	if _, ok := m.byID(id); !ok {
		return fmt.Errorf("profile %q not found", id)
	}
	path := m.ProfileScriptPath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeAtomic(path, []byte(content))
}

// SetProfileScriptEnabled persists the per-profile script toggle.
func (m *Manager) SetProfileScriptEnabled(id string, enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.profiles {
		if m.profiles[i].ID == id {
			old := m.profiles[i].ScriptEnabled
			m.profiles[i].ScriptEnabled = enabled
			if err := m.saveProfilesLocked(); err != nil {
				m.profiles[i].ScriptEnabled = old
				return err
			}
			return nil
		}
	}
	return fmt.Errorf("profile %q not found", id)
}

func readOptionalScript(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// DataDir returns the root directory for Livery data.
func (m *Manager) DataDir() string { return m.dataDir }

// BinDir returns the directory where downloaded core binaries live.
func (m *Manager) BinDir() string { return filepath.Join(m.dataDir, "bin") }

// RuntimeConfigPath returns the path to the compiled Mihomo runtime config (runtime.yaml).
func (m *Manager) RuntimeConfigPath() string {
	return filepath.Join(m.dataDir, "runtime.yaml")
}

// Settings returns a copy of current AppSettings.
func (m *Manager) Settings() model.AppSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.settings
	cp.CustomRules = slices.Clone(m.settings.CustomRules)
	return cp
}

// SaveSettings persists updated AppSettings to disk.
func (m *Manager) SaveSettings(s model.AppSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveSettingsLocked(s)
}

// UpdateSettings merges an edit into the latest preferences under the write lock.
func (m *Manager) UpdateSettings(edit func(*model.AppSettings)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.settings
	s.CustomRules = slices.Clone(s.CustomRules)
	edit(&s)
	return m.saveSettingsLocked(s)
}

func (m *Manager) saveSettingsLocked(s model.AppSettings) error {
	if err := writeJSONAtomic(filepath.Join(m.dataDir, "settings.json"), s); err != nil {
		return err
	}
	m.settings = s
	m.settings.CustomRules = slices.Clone(s.CustomRules)
	return nil
}

// SaveInboundSetting merges a confirmed asynchronous listener change with
// any other preferences saved while the API request was in flight.
func (m *Manager) SaveInboundSetting(field string, want model.AppSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.settings
	switch field {
	case "mixed-port":
		s.MixedPort = want.MixedPort
	case "allow-lan":
		s.AllowLAN = want.AllowLAN
	default:
		return fmt.Errorf("unknown inbound setting %s", field)
	}
	return m.saveSettingsLocked(s)
}

// Profiles returns a snapshot slice of all profiles.
func (m *Manager) Profiles() []model.Profile {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.profiles)
}

// ActiveProfile returns the currently active profile if found.
func (m *Manager) ActiveProfile() (model.Profile, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.profiles {
		if p.ID == m.settings.ActiveProfileID {
			return p, true
		}
	}
	if len(m.profiles) > 0 {
		return m.profiles[0], true
	}
	return model.Profile{}, false
}

// SetActive selects the active profile by ID and persists settings.
func (m *Manager) SetActive(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := false
	for _, p := range m.profiles {
		if p.ID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("profile %q not found", id)
	}
	s := m.settings
	s.ActiveProfileID = id
	return m.saveSettingsLocked(s)
}

// ProfilePath returns the file path of a profile's raw YAML.
func (m *Manager) ProfilePath(p model.Profile) string {
	return filepath.Join(m.dataDir, "profiles", p.FileName)
}

// ReadProfileRaw returns the raw YAML bytes of a profile.
func (m *Manager) ReadProfileRaw(id string) ([]byte, error) {
	p, ok := m.byID(id)
	if !ok {
		return nil, fmt.Errorf("profile %q not found", id)
	}
	return os.ReadFile(m.ProfilePath(p))
}

// ValidateProfileRaw verifies that content is a non-empty YAML mapping before rendering or saving.
func ValidateProfileRaw(content []byte) error {
	trimmed := bytes.TrimSpace(content)
	if len(trimmed) == 0 {
		return errors.New("profile content cannot be empty")
	}
	var check map[string]any
	if err := yaml.Unmarshal(trimmed, &check); err != nil || check == nil {
		if err != nil {
			return fmt.Errorf("invalid YAML: %w", err)
		}
		return errors.New("invalid YAML mapping")
	}
	return nil
}

// WriteProfileRaw validates and saves raw YAML content for a profile.
func (m *Manager) WriteProfileRaw(id string, content []byte) error {
	if err := ValidateProfileRaw(content); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.profiles {
		if m.profiles[i].ID == id {
			path := m.ProfilePath(m.profiles[i])
			if err := writeAtomic(path, content); err != nil {
				return err
			}
			m.profiles[i].UpdatedAt = time.Now()
			m.profiles[i].LastError = ""
			return m.saveProfilesLocked()
		}
	}
	return fmt.Errorf("profile %q not found", id)
}

// UpdateProfileMeta updates a profile's name, URL, auto-update settings, and overrides.
func (m *Manager) UpdateProfileMeta(updated model.Profile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.profiles {
		if m.profiles[i].ID == updated.ID {
			updated.FileName = m.profiles[i].FileName
			updated.ScriptEnabled = m.profiles[i].ScriptEnabled
			m.profiles[i] = updated
			return m.saveProfilesLocked()
		}
	}
	return fmt.Errorf("profile %q not found", updated.ID)
}

// SetDNSMode persists just the selected profile's Mihomo DNS override.
func (m *Manager) SetDNSMode(id, mode string) error {
	if mode != "" && mode != "fake-ip" && mode != "redir-host" {
		return fmt.Errorf("unknown DNS mode %q", mode)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.profiles {
		p := &m.profiles[i]
		if p.ID == id {
			old := p.Override.DNSMode
			p.Override.DNSMode = mode
			if err := m.saveProfilesLocked(); err != nil {
				p.Override.DNSMode = old
				return err
			}
			return nil
		}
	}
	return fmt.Errorf("profile %q not found", id)
}

// CreateBlank creates a new valid Mihomo starter profile.
func (m *Manager) CreateBlank(name string) (model.Profile, error) {
	if strings.TrimSpace(name) == "" {
		name = "New Profile"
	}
	id := newID()
	p := model.Profile{
		ID:              id,
		Name:            name,
		Kind:            "local",
		FileName:        id + ".yaml",
		UpdatedAt:       time.Now(),
		UpdateIntervalH: 24,
		Override:        model.DefaultProfileOverride(),
	}
	if err := os.WriteFile(m.ProfilePath(p), []byte(defaultMihomoStarterConfig), 0o644); err != nil {
		return model.Profile{}, err
	}
	m.mu.Lock()
	m.profiles = append(m.profiles, p)
	err := m.saveProfilesLocked()
	m.mu.Unlock()
	return p, err
}

// ImportLocal imports a local Mihomo/Clash YAML or URI subscription file into the profile store.
func (m *Manager) ImportLocal(name, srcPath string) (model.Profile, error) {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return model.Profile{}, err
	}
	data, err := DetectAndNormalizeProfile(raw)
	if err != nil {
		return model.Profile{}, err
	}
	if strings.TrimSpace(name) == "" {
		base := filepath.Base(srcPath)
		name = strings.TrimSuffix(base, filepath.Ext(base))
	}
	id := newID()
	p := model.Profile{
		ID:              id,
		Name:            name,
		Kind:            "local",
		FileName:        id + ".yaml",
		UpdatedAt:       time.Now(),
		UpdateIntervalH: 24,
		Override:        model.DefaultProfileOverride(),
	}
	if err := os.WriteFile(m.ProfilePath(p), data, 0o644); err != nil {
		return model.Profile{}, err
	}
	m.mu.Lock()
	m.profiles = append(m.profiles, p)
	err = m.saveProfilesLocked()
	m.mu.Unlock()
	return p, err
}

// ImportRemote downloads a remote subscription (Mihomo/Clash YAML or Base64/URI) and saves it as a profile.
func (m *Manager) ImportRemote(ctx context.Context, name, rawURL, userAgent string, useProxy bool) (model.Profile, error) {
	cleaned := unwrapSubDeepLink(strings.TrimSpace(rawURL))
	u, err := url.Parse(cleaned)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return model.Profile{}, errors.New("subscription URL must start with http:// or https://")
	}
	if strings.TrimSpace(name) == "" {
		name = u.Host
	}
	id := newID()
	p := model.Profile{
		ID:              id,
		Name:            name,
		Kind:            "remote",
		URL:             u.String(),
		UserAgent:       userAgent,
		AutoUpdate:      true,
		UpdateIntervalH: 24,
		UseProxyUpdate:  useProxy,
		FileName:        id + ".yaml",
		Override:        model.DefaultProfileOverride(),
	}
	res, err := m.fetchRemote(ctx, p)
	if err != nil {
		return model.Profile{}, err
	}
	if name == u.Host && res.name != "" {
		p.Name = res.name
	}
	p.Usage = res.usage
	p.UpdatedAt = time.Now()
	if err := os.WriteFile(m.ProfilePath(p), res.body, 0o644); err != nil {
		return model.Profile{}, err
	}
	m.mu.Lock()
	m.profiles = append(m.profiles, p)
	err = m.saveProfilesLocked()
	m.mu.Unlock()
	return p, err
}

// RefreshRemote updates an existing remote profile from its subscription URL.
func (m *Manager) RefreshRemote(ctx context.Context, id string) (model.Profile, error) {
	p, ok := m.byID(id)
	if !ok {
		return model.Profile{}, fmt.Errorf("profile %q not found", id)
	}
	if p.Kind != "remote" || p.URL == "" {
		return model.Profile{}, errors.New("profile is not a remote subscription")
	}
	res, err := m.fetchRemote(ctx, p)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.profiles {
		if m.profiles[i].ID == id {
			if err != nil {
				m.profiles[i].LastError = err.Error()
				_ = m.saveProfilesLocked()
				return m.profiles[i], err
			}
			oldPath := m.ProfilePath(m.profiles[i])
			newFileName := m.profiles[i].ID + ".yaml"
			m.profiles[i].FileName = newFileName
			newPath := m.ProfilePath(m.profiles[i])
			if wErr := writeAtomic(newPath, res.body); wErr != nil {
				return m.profiles[i], wErr
			}
			if oldPath != newPath {
				_ = os.Remove(oldPath)
			}
			m.profiles[i].Usage = res.usage
			m.profiles[i].UpdatedAt = time.Now()
			m.profiles[i].LastError = ""
			_ = m.saveProfilesLocked()
			return m.profiles[i], nil
		}
	}
	return p, nil
}

// Duplicate clones an existing profile.
func (m *Manager) Duplicate(id string) (model.Profile, error) {
	src, ok := m.byID(id)
	if !ok {
		return model.Profile{}, fmt.Errorf("profile %q not found", id)
	}
	raw, err := os.ReadFile(m.ProfilePath(src))
	if err != nil {
		return model.Profile{}, err
	}
	ext := filepath.Ext(src.FileName)
	if ext == "" {
		ext = ".yaml"
	}
	cp := src
	cp.ID = newID()
	cp.Name = src.Name + " (Copy)"
	cp.FileName = cp.ID + ext
	cp.UpdatedAt = time.Now()
	if err := os.WriteFile(m.ProfilePath(cp), raw, 0o644); err != nil {
		return model.Profile{}, err
	}
	if scriptRaw, err := os.ReadFile(m.ProfileScriptPath(src.ID)); err == nil {
		dstScript := m.ProfileScriptPath(cp.ID)
		if err := os.MkdirAll(filepath.Dir(dstScript), 0o755); err == nil {
			_ = writeAtomic(dstScript, scriptRaw)
		}
	}
	m.mu.Lock()
	m.profiles = append(m.profiles, cp)
	err = m.saveProfilesLocked()
	m.mu.Unlock()
	return cp, err
}

// Delete removes a profile and its file (keeps at least one profile).
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.profiles) <= 1 {
		return errors.New("at least one profile must remain")
	}
	idx := -1
	for i, p := range m.profiles {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("profile %q not found", id)
	}
	target := m.profiles[idx]
	_ = os.Remove(m.ProfilePath(target))
	_ = os.Remove(m.ProfileScriptPath(target.ID))
	m.profiles = append(m.profiles[:idx], m.profiles[idx+1:]...)
	if m.settings.ActiveProfileID == id {
		m.settings.ActiveProfileID = m.profiles[0].ID
		_ = writeJSONAtomic(filepath.Join(m.dataDir, "settings.json"), m.settings)
	}
	return m.saveProfilesLocked()
}

// CompileActive compiles the active profile with current settings and writes runtime config.
func (m *Manager) CompileActive() (string, []byte, error) {
	compiled, err := m.RenderActive(m.Settings())
	if err != nil {
		return "", nil, err
	}
	outPath, err := m.SaveRuntimeConfig(compiled)
	if err != nil {
		return "", nil, err
	}
	return outPath, compiled, nil
}

// SaveRuntimeConfig replaces the runtime file only after a complete write.
func (m *Manager) SaveRuntimeConfig(compiled []byte) (string, error) {
	path := m.RuntimeConfigPath()
	return path, writeAtomic(path, compiled)
}

// RenderOptions customizes compilation for live execution, dry-run validation, or silent inspection.
type RenderOptions struct {
	IncludeProbe   bool
	LogOutput      bool
	GlobalEnabled  *bool
	GlobalSource   *string
	ProfileEnabled *bool
	ProfileSource  *string
}

// Render compiles raw profile bytes under settings and optional script overrides without writing runtime config.
func (m *Manager) Render(prof model.Profile, raw []byte, settings model.AppSettings, opts RenderOptions) ([]byte, error) {
	var probe model.ExitProbe
	if opts.IncludeProbe {
		probe = m.ExitProbe()
	}
	activeID := prof.ID
	if activeID == "" {
		activeID = settings.ActiveProfileID
	}
	scripts := mihomoScripts{
		TimeoutMs: settings.ScriptTimeoutMs,
		API: scriptHostAPI{
			ListProfiles: func() []ScriptProfileMeta {
				return m.scriptProfiles(activeID)
			},
			ReadProfileJSON: func(nameOrID string) (string, []byte, bool, error) {
				return m.readProfileJSONWithOverride(nameOrID, prof.ID, raw)
			},
		},
	}
	if opts.LogOutput {
		m.mu.RLock()
		scripts.OnLog = m.scriptLog
		m.mu.RUnlock()
	}
	globalOn := settings.GlobalScriptEnabled
	if opts.GlobalEnabled != nil {
		globalOn = *opts.GlobalEnabled
	}
	if globalOn {
		if opts.GlobalSource != nil {
			scripts.GlobalSource = *opts.GlobalSource
		} else {
			src, err := m.ReadGlobalScript()
			if err != nil {
				return nil, fmt.Errorf("read global script: %w", err)
			}
			scripts.GlobalSource = src
		}
	}
	profileOn := prof.ScriptEnabled
	if opts.ProfileEnabled != nil {
		profileOn = *opts.ProfileEnabled
	}
	if profileOn {
		if opts.ProfileSource != nil {
			scripts.ProfileSource = *opts.ProfileSource
		} else {
			src, err := readOptionalScript(m.ProfileScriptPath(prof.ID))
			if err != nil {
				return nil, fmt.Errorf("read profile script: %w", err)
			}
			scripts.ProfileSource = src
		}
	}
	return compileMihomo(raw, prof, settings, probe, scripts)
}

// RenderProfileByID compiles a stored profile by ID without writing runtime config.
func (m *Manager) RenderProfileByID(id string, settings model.AppSettings, opts RenderOptions) ([]byte, error) {
	prof, ok := m.byID(id)
	if !ok {
		return nil, fmt.Errorf("profile %q not found", id)
	}
	raw, err := os.ReadFile(m.ProfilePath(prof))
	if err != nil {
		return nil, err
	}
	return m.Render(prof, raw, settings, opts)
}

func (m *Manager) scriptProfiles(activeID string) []ScriptProfileMeta {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ScriptProfileMeta, 0, len(m.profiles))
	for _, p := range m.profiles {
		out = append(out, ScriptProfileMeta{
			ID:     p.ID,
			Name:   p.Name,
			Kind:   p.Kind,
			Active: p.ID == activeID,
		})
	}
	return out
}

func (m *Manager) readProfileJSONWithOverride(nameOrID, overrideID string, overrideRaw []byte) (string, []byte, bool, error) {
	trimmed := strings.TrimSpace(nameOrID)
	if trimmed == "" {
		return "", nil, false, nil
	}
	m.mu.RLock()
	var target model.Profile
	found := false
	// Match exact ID first, then exact Name, then trimmed Name so names with padding round-trip.
	for _, p := range m.profiles {
		if p.ID == nameOrID || p.ID == trimmed {
			target = p
			found = true
			break
		}
	}
	if !found {
		for _, p := range m.profiles {
			if p.Name == nameOrID {
				target = p
				found = true
				break
			}
		}
	}
	if !found {
		for _, p := range m.profiles {
			if strings.TrimSpace(p.Name) == trimmed {
				target = p
				found = true
				break
			}
		}
	}
	m.mu.RUnlock()
	if !found {
		return "", nil, false, nil
	}
	raw := overrideRaw
	if overrideID == "" || target.ID != overrideID || len(raw) == 0 {
		var err error
		raw, err = os.ReadFile(m.ProfilePath(target))
		if err != nil {
			return target.ID, nil, true, err
		}
	}
	cfg, err := parseRawProfileConfig(raw)
	if err != nil {
		return target.ID, nil, true, err
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return target.ID, nil, true, err
	}
	return target.ID, encoded, true, nil
}

// RenderActive compiles proposed settings, with the exit probe's entry, without replacing the
// running core's file.
func (m *Manager) RenderActive(settings model.AppSettings) ([]byte, error) {
	prof, ok := m.ActiveProfile()
	if !ok {
		return nil, errors.New("no active profile")
	}
	return m.RenderProfileByID(prof.ID, settings, RenderOptions{IncludeProbe: true, LogOutput: true})
}

// ActiveRules parses routing rules from the active profile without writing runtime config to disk.
func (m *Manager) ActiveRules() []model.RuleEntry {
	prof, ok := m.ActiveProfile()
	if !ok {
		return nil
	}
	compiled, err := m.RenderProfileByID(prof.ID, m.Settings(), RenderOptions{IncludeProbe: false, LogOutput: false})
	if err != nil {
		return nil
	}
	return ParseRulesFromConfig(compiled)
}

type remoteFetchResult struct {
	body  []byte
	usage model.SubscriptionInfo
	name  string
}

func (m *Manager) fetchRemote(ctx context.Context, p model.Profile) (remoteFetchResult, error) {
	s := m.Settings()
	tr := &http.Transport{Proxy: nil}
	defer tr.CloseIdleConnections()
	if p.UseProxyUpdate {
		if proxyURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", m.resolveProxyMixedPort(s))); err == nil {
			tr.Proxy = http.ProxyURL(proxyURL)
		}
	}
	client := &http.Client{Transport: tr, Timeout: 25 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		return remoteFetchResult{}, err
	}
	ua := strings.TrimSpace(p.UserAgent)
	if ua == "" {
		ua = "mihomo/1.19.0 (clash.meta; Livery)"
	}
	req.Header.Set("User-Agent", ua)

	resp, err := client.Do(req)
	if err != nil {
		return remoteFetchResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return remoteFetchResult{}, fmt.Errorf("HTTP %d fetching subscription", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return remoteFetchResult{}, err
	}
	formatted, err := DetectAndNormalizeProfile(body)
	if err != nil {
		return remoteFetchResult{}, err
	}
	return remoteFetchResult{
		body:  formatted,
		usage: parseUserInfo(resp.Header.Get("Subscription-Userinfo")),
		name:  parseContentDispositionName(resp.Header.Get("Content-Disposition")),
	}, nil
}

func parseUserInfo(hdr string) model.SubscriptionInfo {
	var info model.SubscriptionInfo
	for _, part := range strings.Split(hdr, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			info.Upload = n
		case "download":
			info.Download = n
		case "total":
			info.Total = n
		case "expire":
			info.Expire = n
		}
	}
	return info
}

func parseContentDispositionName(hdr string) string {
	for _, part := range strings.Split(hdr, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(k, "filename") {
			v = strings.Trim(v, `" '`)
			return strings.TrimSuffix(v, filepath.Ext(v))
		}
	}
	return ""
}

func (m *Manager) byID(id string) (model.Profile, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.profiles {
		if p.ID == id {
			return p, true
		}
	}
	return model.Profile{}, false
}

func (m *Manager) loadSettings() error {
	b, err := os.ReadFile(filepath.Join(m.dataDir, "settings.json"))
	if err != nil {
		return err
	}
	s := model.DefaultSettings()
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	// Migrate legacy geo_source into unified download_source when download_source is absent.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err == nil {
		if _, hasDownload := raw["download_source"]; !hasDownload {
			if legacyGeo, ok := raw["geo_source"]; ok {
				var src string
				if json.Unmarshal(legacyGeo, &src) == nil && strings.TrimSpace(src) != "" {
					s.DownloadSource = model.NormalizeDownloadSource(model.DownloadSource(src))
				}
			}
		}
	}
	s = s.WithDefaults()
	m.mu.Lock()
	m.settings = s
	m.mu.Unlock()
	return nil
}

func (m *Manager) loadProfiles() error {
	b, err := os.ReadFile(filepath.Join(m.dataDir, "profiles.json"))
	if err != nil {
		return err
	}
	var list []model.Profile
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	m.mu.Lock()
	m.profiles = list
	m.mu.Unlock()
	return nil
}

func (m *Manager) saveProfilesLocked() error {
	return writeJSONAtomic(filepath.Join(m.dataDir, "profiles.json"), m.profiles)
}

func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'))
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".livery-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func unwrapSubDeepLink(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if u.Scheme == "clash" {
		if target := u.Query().Get("url"); target != "" {
			return target
		}
	}
	return raw
}

// ParseClashInstallURL recognizes the subscription installation action from the OS.
func ParseClashInstallURL(raw string) (target, name string, ok bool) {
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != "clash" || !strings.EqualFold(link.Host, "install-config") || link.User != nil || (link.Path != "" && link.Path != "/") {
		return "", "", false
	}
	query, err := url.ParseQuery(link.RawQuery)
	if err != nil || len(query["url"]) != 1 {
		return "", "", false
	}
	sub, err := url.Parse(query.Get("url"))
	if err != nil || (sub.Scheme != "https" && sub.Scheme != "http") || sub.Hostname() == "" {
		return "", "", false
	}
	return sub.String(), strings.TrimSpace(query.Get("name")), true
}
