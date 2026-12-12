package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	imagedata "github.com/nicolaskrawec/PicaGo/internal/image"
)

func TestKeepCurrentImage(t *testing.T) {
	previous := []string{"a.jpg", "b.jpg", "c.jpg"}
	tests := []struct {
		name    string
		images  []string
		current string
		want    []string
	}{
		{"still listed", []string{"a.jpg", "b.jpg", "c.jpg", "d.jpg"}, "b.jpg", []string{"a.jpg", "b.jpg", "c.jpg", "d.jpg"}},
		{"deleted", []string{"a.jpg", "c.jpg"}, "b.jpg", []string{"a.jpg", "b.jpg", "c.jpg"}},
		{"last deleted", []string{"a.jpg", "b.jpg"}, "c.jpg", []string{"a.jpg", "b.jpg", "c.jpg"}},
		{"folder emptied", nil, "b.jpg", []string{"b.jpg"}},
		{"unknown current", []string{"a.jpg"}, "z.jpg", []string{"a.jpg"}},
	}
	for _, test := range tests {
		if got := keepCurrentImage(previous, test.images, test.current); !slices.Equal(got, test.want) {
			t.Errorf("%s: keepCurrentImage = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestFolderWatchListsAddedAndRemovedImages(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.jpg")
	write("b.jpg")
	current := filepath.Join(dir, "a.jpg")
	v := Viewer{
		folderSortModes: make(map[string]imageSortMode),
		imageA:          &imagedata.LoadedImage{FilePath: current},
	}
	defer func() {
		if v.folderWatch != nil {
			v.folderWatch.close()
		}
	}()

	waitFor := func(what string, done func([]string) bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			images, _, _ := v.navigationImagePaths(current)
			v.collectNavigationScan()
			v.updateFolderWatch()
			if v.navigationScanResults == nil && done(images) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		images, _, _ := v.navigationImagePaths(current)
		t.Fatalf("%s: images = %v", what, images)
	}

	waitFor("first listing", func(images []string) bool { return len(images) == 2 && v.folderWatch != nil })
	// Give the system watch a moment to start before changing the folder.
	time.Sleep(200 * time.Millisecond)

	write("c.png")
	write("notes.txt")
	waitFor("added image", func(images []string) bool {
		return slices.Equal(images, []string{filepath.Join(dir, "a.jpg"), filepath.Join(dir, "b.jpg"), filepath.Join(dir, "c.png")})
	})

	if err := os.Remove(filepath.Join(dir, "b.jpg")); err != nil {
		t.Fatal(err)
	}
	waitFor("removed image", func(images []string) bool {
		return slices.Equal(images, []string{filepath.Join(dir, "a.jpg"), filepath.Join(dir, "c.png")})
	})

	if err := os.Remove(current); err != nil {
		t.Fatal(err)
	}
	waitFor("removed current image", func(images []string) bool {
		_, index, _ := v.navigationImagePaths(current)
		return slices.Equal(images, []string{filepath.Join(dir, "a.jpg"), filepath.Join(dir, "c.png")}) && index == 0 &&
			v.folderRefreshResults == nil && !v.folderRefreshPending
	})
}
