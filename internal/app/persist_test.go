package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nicolaskrawec/PicaGo/internal/render"
)

func TestImageViewStatesMergeWithOtherWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), imageStatesFileName)
	keyA := imageViewStateKey("a.jpg")
	keyB := imageViewStateKey("b.jpg")
	keyC := imageViewStateKey("c.jpg")

	// Another window saved A and C earlier.
	other := map[string]render.View{keyA: {Gamma: 2}, keyC: {Exposure: 1}}
	if err := writeImageViewStates(path, other, map[string]bool{keyA: true, keyC: true}); err != nil {
		t.Fatal(err)
	}

	// This window only changed B and reset C; its stale copy of A must not
	// overwrite the file.
	mine := map[string]render.View{keyA: {Gamma: 3}, keyB: {Contrast: 2}}
	if err := writeImageViewStates(path, mine, map[string]bool{keyB: true, keyC: true}); err != nil {
		t.Fatal(err)
	}

	got := readImageViewStates(path)
	if got[keyA].Gamma != 2 {
		t.Errorf("A gamma = %v, want 2 (kept from the other window)", got[keyA].Gamma)
	}
	if got[keyB].Contrast != 2 {
		t.Errorf("B contrast = %v, want 2", got[keyB].Contrast)
	}
	if _, exists := got[keyC]; exists {
		t.Error("C was reset in this window but is still persisted")
	}
}

func TestSaveImageViewStatesSkipsUnchangedAndClearsDirty(t *testing.T) {
	dirty := map[string]bool{}
	if err := saveImageViewStates(nil, dirty); err != nil {
		t.Fatal(err)
	}
	if len(dirty) != 0 {
		t.Fatal("empty dirty set changed")
	}
}

func TestCorruptSettingsFileIsKeptAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), imageStatesFileName)
	if err := os.WriteFile(path, []byte(`{"fnv1a64:`), 0600); err != nil {
		t.Fatal(err)
	}
	if states := readImageViewStates(path); len(states) != 0 {
		t.Fatalf("corrupt file produced %d states", len(states))
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Fatalf("corrupt file was not kept aside: %v", err)
	}
}

func TestFolderSortModeMergesAndClears(t *testing.T) {
	path := filepath.Join(t.TempDir(), folderSettingsFileName)
	keyA := folderSettingsKey("photos")
	keyB := folderSettingsKey("scans")
	if err := writeFolderSortMode(path, keyA, imageSortByCaptureDateDescending); err != nil {
		t.Fatal(err)
	}
	if err := writeFolderSortMode(path, keyB, imageSortByNameDescending); err != nil {
		t.Fatal(err)
	}
	if err := writeFolderSortMode(path, keyB, imageSortByNameAscending); err != nil {
		t.Fatal(err)
	}
	modes := readFolderSortModes(path)
	if modes[keyA] != imageSortByCaptureDateDescending {
		t.Errorf("photos mode = %v, want capture date descending", modes[keyA])
	}
	if _, exists := modes[keyB]; exists {
		t.Error("default mode should not be persisted")
	}
	matches, _ := filepath.Glob(path + ".*.tmp")
	if len(matches) != 0 {
		t.Errorf("temporary files left behind: %v", matches)
	}
}
