package image

import (
	"bytes"
	"encoding/binary"
	stdimage "image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func solidImage(width, height int, fill color.RGBA) *stdimage.RGBA {
	img := stdimage.NewRGBA(stdimage.Rect(0, 0, width, height))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = fill.R, fill.G, fill.B, fill.A
	}
	return img
}

func encodeJPEG(t *testing.T, img stdimage.Image) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// withEXIFThumbnail inserts an APP1 EXIF segment holding the orientation in
// IFD0 and the thumbnail JPEG in IFD1, like a camera does.
func withEXIFThumbnail(main, thumbnail []byte, orientation uint16) []byte {
	order := binary.LittleEndian
	const ifd0 = 8
	const ifd1 = ifd0 + 2 + 12 + 4
	const data = ifd1 + 2 + 2*12 + 4
	tiff := make([]byte, data)
	copy(tiff, "II*\x00")
	order.PutUint32(tiff[4:], ifd0)
	order.PutUint16(tiff[ifd0:], 1)
	entry := tiff[ifd0+2:]
	order.PutUint16(entry, 0x0112)
	order.PutUint16(entry[2:], 3)
	order.PutUint32(entry[4:], 1)
	order.PutUint16(entry[8:], orientation)
	order.PutUint32(tiff[ifd0+2+12:], ifd1)
	order.PutUint16(tiff[ifd1:], 2)
	for i, tag := range []struct{ id, value uint32 }{{0x0201, data}, {0x0202, uint32(len(thumbnail))}} {
		entry := tiff[ifd1+2+12*i:]
		order.PutUint16(entry, uint16(tag.id))
		order.PutUint16(entry[2:], 4)
		order.PutUint32(entry[4:], 1)
		order.PutUint32(entry[8:], tag.value)
	}
	tiff = append(tiff, thumbnail...)
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(len(payload)+2))
	segment = append(segment, payload...)
	result := append([]byte{}, main[:2]...)
	result = append(result, segment...)
	return append(result, main[2:]...)
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertNear(t *testing.T, label string, got color.Color, want color.RGBA) {
	t.Helper()
	r, g, b, _ := got.RGBA()
	for _, pair := range [][2]int{{int(r >> 8), int(want.R)}, {int(g >> 8), int(want.G)}, {int(b >> 8), int(want.B)}} {
		if diff := pair[0] - pair[1]; diff < -40 || diff > 40 {
			t.Fatalf("%s: color %v, want near %v", label, got, want)
		}
	}
}

func TestThumbnailUsesEmbeddedEXIFThumbnailAndCropsLetterbox(t *testing.T) {
	red := color.RGBA{220, 30, 30, 255}
	green := color.RGBA{30, 200, 30, 255}
	// The main image is red; the embedded one is green, so the test can tell
	// which one was used. It is a 4:3 frame with black bars around a 3:2 area.
	embedded := solidImage(160, 120, color.RGBA{A: 255})
	for y := 7; y < 113; y++ {
		for x := 0; x < 160; x++ {
			embedded.SetRGBA(x, y, green)
		}
	}
	data := withEXIFThumbnail(encodeJPEG(t, solidImage(600, 400, red)), encodeJPEG(t, embedded), 1)
	thumbnail, err := DecodeFileThumbnail(writeTemp(t, "camera.jpg", data), 128)
	if err != nil {
		t.Fatal(err)
	}
	if got := thumbnail.Bounds().Size(); got != stdimage.Pt(128, 85) {
		t.Fatalf("thumbnail size = %v, want (128,85): bars cropped to 3:2", got)
	}
	assertNear(t, "top row", thumbnail.At(64, 1), green)
	assertNear(t, "centre", thumbnail.At(64, 42), green)
}

func TestEmbeddedThumbnailWithoutBarsIsStretchedBack(t *testing.T) {
	green := color.RGBA{30, 200, 30, 255}
	data := withEXIFThumbnail(encodeJPEG(t, solidImage(600, 400, color.RGBA{200, 0, 0, 255})), encodeJPEG(t, solidImage(160, 120, green)), 1)
	thumbnail, err := DecodeFileThumbnail(writeTemp(t, "squeezed.jpg", data), 160)
	if err != nil {
		t.Fatal(err)
	}
	if got := thumbnail.Bounds().Size(); got != stdimage.Pt(160, 107) {
		t.Fatalf("thumbnail size = %v, want (160,107)", got)
	}
	assertNear(t, "edge", thumbnail.At(80, 1), green)
}

func TestEmbeddedThumbnailFollowsEXIFOrientation(t *testing.T) {
	// Left half blue, right half yellow in the stored (unrotated) frame.
	embedded := solidImage(150, 100, color.RGBA{0, 0, 230, 255})
	for y := 0; y < 100; y++ {
		for x := 75; x < 150; x++ {
			embedded.SetRGBA(x, y, color.RGBA{230, 230, 0, 255})
		}
	}
	data := withEXIFThumbnail(encodeJPEG(t, solidImage(600, 400, color.RGBA{A: 255})), encodeJPEG(t, embedded), 6)
	thumbnail, err := DecodeFileThumbnail(writeTemp(t, "rotated.jpg", data), 150)
	if err != nil {
		t.Fatal(err)
	}
	if got := thumbnail.Bounds().Size(); got != stdimage.Pt(100, 150) {
		t.Fatalf("thumbnail size = %v, want portrait (100,150)", got)
	}
	// Rotating 90° clockwise moves the stored left half to the top.
	assertNear(t, "top", thumbnail.At(50, 10), color.RGBA{0, 0, 230, 255})
	assertNear(t, "bottom", thumbnail.At(50, 140), color.RGBA{230, 230, 0, 255})
}

func TestTooSmallEmbeddedThumbnailFallsBackToFullDecode(t *testing.T) {
	red := color.RGBA{220, 30, 30, 255}
	data := withEXIFThumbnail(encodeJPEG(t, solidImage(600, 400, red)), encodeJPEG(t, solidImage(48, 32, color.RGBA{0, 200, 0, 255})), 1)
	thumbnail, err := DecodeFileThumbnail(writeTemp(t, "tiny.jpg", data), 128)
	if err != nil {
		t.Fatal(err)
	}
	if got := thumbnail.Bounds().Size(); got != stdimage.Pt(128, 85) {
		t.Fatalf("thumbnail size = %v, want (128,85)", got)
	}
	assertNear(t, "decoded from the main image", thumbnail.At(64, 42), red)
}

func TestPreviewKeepsFullSizeWhenJPEGCannotShrinkCheaply(t *testing.T) {
	data := encodeJPEG(t, solidImage(600, 400, color.RGBA{100, 100, 100, 255}))
	for _, test := range []struct {
		screen int
		want   stdimage.Point
	}{
		{400, stdimage.Pt(600, 400)}, // 600 < 2*400: keep the original.
		{300, stdimage.Pt(300, 200)}, // 600 >= 2*300: a scaled decode is cheaper.
		{800, stdimage.Pt(600, 400)}, // Already smaller than the screen.
	} {
		decoded, err := DecodeFileForDisplay(writeTemp(t, "photo.jpg", data), test.screen)
		if err != nil {
			t.Fatal(err)
		}
		if got := decoded.Preview.Bounds().Size(); got != test.want {
			t.Errorf("screen %d: preview %v, want %v", test.screen, got, test.want)
		}
	}
}

func TestOrientRGBAMatchesGenericOrientation(t *testing.T) {
	rgba := stdimage.NewRGBA(stdimage.Rect(0, 0, 7, 4))
	for i := range rgba.Pix {
		rgba.Pix[i] = byte(i*37 + 11)
	}
	for i := 3; i < len(rgba.Pix); i += 4 {
		rgba.Pix[i] = 255
	}
	// An NRGBA copy takes the generic path through At and Set.
	nrgba := stdimage.NewNRGBA(rgba.Bounds())
	copy(nrgba.Pix, rgba.Pix)
	for orientation := 2; orientation <= 8; orientation++ {
		fast := applyEXIFOrientation(rgba, orientation)
		generic := applyEXIFOrientation(nrgba, orientation)
		if fast.Bounds() != generic.Bounds() {
			t.Fatalf("orientation %d: bounds %v, want %v", orientation, fast.Bounds(), generic.Bounds())
		}
		for y := 0; y < fast.Bounds().Dy(); y++ {
			for x := 0; x < fast.Bounds().Dx(); x++ {
				if fast.At(x, y) != color.RGBAModel.Convert(generic.At(x, y)) {
					t.Fatalf("orientation %d: pixel (%d,%d) differs", orientation, x, y)
				}
			}
		}
	}
}
