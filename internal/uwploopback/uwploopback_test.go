package uwploopback

import (
	"runtime"
	"slices"
	"testing"
)

func TestIsAppContainerSID(t *testing.T) {
	valid := []string{
		"S-1-15-2-1-2-3-4-5-6-7",
		"s-1-15-2-3624051433-2125758914-1423191267-1740899205-1073925389-3782572162-737981194",
	}
	for _, s := range valid {
		if !IsAppContainerSID(s) {
			t.Errorf("expected %q to be a valid AppContainer SID", s)
		}
	}
	invalid := []string{
		"",
		"S-1-5-18",
		"S-1-15-2-",
		"S-1-15-2-abc",
		"S-1-15-2-1--2",
		"S-1-15-3-1024",
	}
	for _, s := range invalid {
		if IsAppContainerSID(s) {
			t.Errorf("expected %q to be rejected as non-AppContainer SID", s)
		}
	}
}

func TestMergeExemptSIDsPreservesUnknownEntries(t *testing.T) {
	existing := []string{
		"S-1-15-2-100", // unknown / system entry not shown in UI
		"s-1-15-2-200", // will be removed
		"S-1-15-2-300", // stays
	}
	got := MergeExemptSIDs(existing, Changes{
		Add:    []string{"S-1-15-2-300", "s-1-15-2-400"},
		Remove: []string{"S-1-15-2-200"},
	})
	want := []string{"S-1-15-2-100", "S-1-15-2-300", "S-1-15-2-400"}
	if !slices.Equal(got, want) {
		t.Fatalf("MergeExemptSIDs = %v, want %v", got, want)
	}
}

func TestDiffApps(t *testing.T) {
	apps := []AppContainer{
		{SID: "S-1-15-2-1", Exempt: true},
		{SID: "S-1-15-2-2", Exempt: false},
		{SID: "S-1-15-2-3", Exempt: true},
	}
	desired := map[string]bool{
		"S-1-15-2-1": true,
		"S-1-15-2-2": true,
		"S-1-15-2-3": false,
	}
	ch := DiffApps(apps, desired)
	if !slices.Equal(ch.Add, []string{"S-1-15-2-2"}) {
		t.Fatalf("Add = %v, want [S-1-15-2-2]", ch.Add)
	}
	if !slices.Equal(ch.Remove, []string{"S-1-15-2-3"}) {
		t.Fatalf("Remove = %v, want [S-1-15-2-3]", ch.Remove)
	}
}

func TestFallbackDisplayName(t *testing.T) {
	if got := fallbackDisplayName("Microsoft Store", "Microsoft.WindowsStore_8wekyb3d8bbwe"); got != "Microsoft Store" {
		t.Fatalf("got %q, want Microsoft Store", got)
	}
	if got := fallbackDisplayName("@{Microsoft.WindowsStore?ms-resource://...}", "Microsoft.WindowsStore_8wekyb3d8bbwe"); got != "Microsoft.WindowsStore" {
		t.Fatalf("got %q, want Microsoft.WindowsStore", got)
	}
}

func TestSortContainersOrdersExemptThenNamedThenGUID(t *testing.T) {
	items := []AppContainer{
		{SID: "S-1-15-2-1", DisplayName: "1527c705-839a-4832-9118-54d4Bd6a0c89", Exempt: false},
		{SID: "S-1-15-2-2", DisplayName: "Xbox", Exempt: false},
		{SID: "S-1-15-2-3", DisplayName: "ChatGPT", Exempt: true},
		{SID: "S-1-15-2-4", DisplayName: "Microsoft Store", Exempt: false},
	}
	sortContainers(items)
	got := []string{items[0].DisplayName, items[1].DisplayName, items[2].DisplayName, items[3].DisplayName}
	want := []string{"ChatGPT", "Microsoft Store", "Xbox", "1527c705-839a-4832-9118-54d4Bd6a0c89"}
	if !slices.Equal(got, want) {
		t.Fatalf("sortContainers order = %v, want %v", got, want)
	}
}

func TestListOnWindowsReadOnly(t *testing.T) {
	if runtime.GOOS != "windows" {
		if Supported() {
			t.Fatal("expected Supported() == false on non-Windows")
		}
		return
	}
	if !Supported() {
		t.Fatal("expected Supported() == true on Windows")
	}
	apps, err := List()
	if err != nil {
		t.Fatalf("List() failed on Windows: %v", err)
	}
	if len(apps) == 0 {
		t.Fatal("expected at least one AppContainer on Windows host")
	}
	for _, a := range apps {
		if !IsAppContainerSID(a.SID) {
			t.Errorf("unexpected SID format %q (%s)", a.SID, a.Name)
		}
		if a.DisplayName == "" {
			t.Errorf("empty DisplayName for %q (%s)", a.SID, a.Name)
		}
	}
	// Spot-check sample output in verbose test runs.
	limit := min(len(apps), 10)
	for i := range limit {
		t.Logf("sample[%d]: display=%q name=%q exempt=%v sid=%s", i, apps[i].DisplayName, apps[i].Name, apps[i].Exempt, apps[i].SID)
	}
}
