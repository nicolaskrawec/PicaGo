package image

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkWorkload replays what the viewer does with real photographs:
// screen-sized previews on a large and a small window, embedded thumbnails
// and full-resolution decodes for zooming. It is used to measure decoding
// performance, for example:
//
//	go test ./internal/image -run "^$" -bench Workload
//
// PICAGO_BENCH_GLOB selects the JPEG files, for example
// E:\photos\DCIM\DSC02*.JPG. The benchmark is skipped when it is unset.
func BenchmarkWorkload(b *testing.B) {
	pattern := os.Getenv("PICAGO_BENCH_GLOB")
	if pattern == "" {
		b.Skip("PICAGO_BENCH_GLOB is not set")
	}
	paths, err := filepath.Glob(pattern)
	if err != nil || len(paths) == 0 {
		b.Fatalf("no file matches %q", pattern)
	}
	files := make([][]byte, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		files = append(files, data) // Measure decoding, not the disk.
	}

	run := func(name string, decode func(data []byte) error) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				if err := decode(files[i%len(files)]); err != nil {
					b.Fatal(err)
				}
				i++
			}
		})
	}
	// The viewer reads files, not bytes: these go through the same path,
	// from the operating system's cache after the first pass.
	runFiles := func(name string, decode func(path string) error) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				if err := decode(paths[i%len(paths)]); err != nil {
					b.Fatal(err)
				}
				i++
			}
		})
	}
	runFiles("file-preview-3440", func(path string) error {
		decoded, err := DecodeFileForDisplay(path, 3440)
		decoded.Release()
		return err
	})
	runFiles("file-full-resolution", func(path string) error {
		decoded, err := DecodeFile(path)
		decoded.Release()
		return err
	})
	preview := func(screen int) func([]byte) error {
		return func(data []byte) error {
			decoded, err := decodePreviewFromReader(bytes.NewReader(data), "photo.jpg", "photo.jpg", screen)
			decoded.Release()
			return err
		}
	}
	run("preview-3440", preview(3440))
	run("preview-1280", preview(1280))
	run("thumbnail-embedded", func(data []byte) error {
		reader := bytes.NewReader(data)
		config, err := validateImageConfig(reader)
		if err != nil {
			return err
		}
		embeddedJPEGThumbnail(reader, config.Width, config.Height, 96)
		return nil
	})
	run("thumbnail-full-decode", func(data []byte) error {
		_, err := decodeWithOptions(bytes.NewReader(data), "photo.jpg", "photo.jpg", decodeOptions{
			maxDimension: 128, skipEXIF: true, firstFrameOnly: true,
		})
		return err
	})
	run("full-resolution", func(data []byte) error {
		decoded, err := decodeFromReader(bytes.NewReader(data), "photo.jpg", "photo.jpg", 0)
		decoded.Release()
		return err
	})
}
