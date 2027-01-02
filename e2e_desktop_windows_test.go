//go:build windows

package main

import (
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestBuildWindowsEnvBlockDeduplicatesCaseInsensitively(t *testing.T) {
	block, err := buildWindowsEnvBlock([]string{
		"livery_data_dir=C:\\real-user-data",
		"PATH=C:\\Windows",
		"LIVERY_DATA_DIR=C:\\isolated-e2e-temp",
		"MYGO_AUTOMATION=C:\\old.sock",
		"mygo_automation=C:\\new.sock",
	})
	if err != nil {
		t.Fatalf("buildWindowsEnvBlock: %v", err)
	}
	if len(block) < 2 || block[len(block)-1] != 0 || block[len(block)-2] != 0 {
		t.Fatalf("expected double-NUL terminated UTF-16 env block, got tail %v", block[max(0, len(block)-4):])
	}

	var entries []string
	start := 0
	for i := 0; i < len(block)-1; i++ {
		if block[i] == 0 {
			entries = append(entries, syscall.UTF16ToString(block[start:i]))
			start = i + 1
		}
	}

	want := []string{
		"LIVERY_DATA_DIR=C:\\isolated-e2e-temp",
		"mygo_automation=C:\\new.sock",
		"PATH=C:\\Windows",
	}
	if !slices.Equal(entries, want) {
		t.Fatalf("deduplicated env block mismatch:\ngot:  %v\nwant: %v", entries, want)
	}
	for _, kv := range entries {
		if strings.Contains(kv, "real-user-data") || strings.Contains(kv, "old.sock") {
			t.Fatalf("stale duplicate env entry leaked into block: %q", kv)
		}
	}
}
