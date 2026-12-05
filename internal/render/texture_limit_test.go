package render

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"

	imagedata "github.com/nicolaskrawec/PicaGo/internal/image"
)

// A panorama wider than the GPU texture limit used to make Ebitengine panic
// while flushing its command queue, which crashed the viewer.
func TestPanoramaWiderThanTextureLimitUploads(t *testing.T) {
	panorama := image.NewRGBA(image.Rect(0, 0, 20000, 8))
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, panorama); err != nil {
		t.Fatal(err)
	}
	decoded, err := imagedata.DecodeBytes(encoded.Bytes(), "panorama.png", "panorama.png")
	if err != nil {
		t.Fatal(err)
	}
	loaded := imagedata.NewLoadedImage(decoded)
	defer loaded.Release()
	if loaded.Width != 20000 {
		t.Fatalf("metadata width = %d, want 20000", loaded.Width)
	}
	destination := ebiten.NewImage(16, 16)
	defer destination.Deallocate()
	DrawImage(destination, loaded, 16, 16, View{Zoom: 1, Alpha: 1}, false)
	// Reading pixels flushes the queue and allocates the texture on the GPU.
	destination.ReadPixels(make([]byte, 4*16*16))
}
