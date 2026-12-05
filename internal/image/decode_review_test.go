package image

import (
	"bytes"
	stdimage "image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func encodePNG(t *testing.T, img stdimage.Image) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestFullDecodeIsBoundedByTextureLimit(t *testing.T) {
	SetMaxTextureDimension(66) // 64 usable pixels after padding.
	defer SetMaxTextureDimension(0)

	data := encodePNG(t, stdimage.NewRGBA(stdimage.Rect(0, 0, 256, 32)))
	decoded, err := DecodeBytes(data, "wide.png", "wide.png")
	if err != nil {
		t.Fatal(err)
	}
	if got := decoded.Image.Bounds().Size(); got.X != 64 || got.Y != 8 {
		t.Fatalf("texture size = %v, want (64,8)", got)
	}
	if decoded.Width != 256 || decoded.Height != 32 {
		t.Fatalf("metadata = %dx%d, want original 256x32", decoded.Width, decoded.Height)
	}

	preview, err := decodePreviewFromReader(bytes.NewReader(data), "wide.png", "wide.png", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got := preview.Preview.Bounds().Dx(); got != 64 {
		t.Fatalf("preview width = %d, want the 64 pixel texture limit", got)
	}
}

func TestTransparencyIsDetectedFromPixels(t *testing.T) {
	opaque := stdimage.NewNRGBA(stdimage.Rect(0, 0, 8, 8))
	for i := 3; i < len(opaque.Pix); i += 4 {
		opaque.Pix[i] = 0xff
	}
	transparent := stdimage.NewNRGBA(stdimage.Rect(0, 0, 8, 8))
	copy(transparent.Pix, opaque.Pix)
	transparent.SetNRGBA(5, 5, color.NRGBA{A: 0})

	for _, test := range []struct {
		name string
		img  stdimage.Image
		want bool
	}{
		{"opaque alpha channel", opaque, false},
		{"one transparent pixel", transparent, true},
	} {
		data := encodePNG(t, test.img)
		for _, dimension := range []int{0, 4} {
			decoded, err := decodeFromReader(bytes.NewReader(data), "image.png", "image.png", dimension)
			if err != nil {
				t.Fatal(err)
			}
			if decoded.HasTransparency != test.want {
				t.Errorf("%s (maxDimension %d): HasTransparency = %v, want %v", test.name, dimension, decoded.HasTransparency, test.want)
			}
		}
	}
}

func TestDecodedPixelsArePackedRGBA(t *testing.T) {
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, stdimage.NewRGBA(stdimage.Rect(0, 0, 64, 32)), nil); err != nil {
		t.Fatal(err)
	}
	for _, dimension := range []int{0, 16} {
		decoded, err := decodeFromReader(bytes.NewReader(encoded.Bytes()), "photo.jpg", "photo.jpg", dimension)
		if err != nil {
			t.Fatal(err)
		}
		texture := decoded.Image
		if dimension > 0 {
			texture = decoded.Preview
		}
		if _, ok := texture.(*stdimage.RGBA); !ok {
			t.Errorf("maxDimension %d: texture source is %T, want *image.RGBA", dimension, texture)
		}
	}

	gray := stdimage.NewGray(stdimage.Rect(0, 0, 8, 8))
	decoded, err := decodeFromReader(bytes.NewReader(encodePNG(t, gray)), "gray.png", "gray.png", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded.Image.(*stdimage.RGBA); !ok {
		t.Errorf("grayscale PNG is %T, want *image.RGBA", decoded.Image)
	}
}

func TestGIFThumbnailUsesFirstFrameOnly(t *testing.T) {
	palette := color.Palette{color.Black, color.White}
	animation := &gif.GIF{Config: stdimage.Config{Width: 16, Height: 8, ColorModel: palette}}
	for i := 0; i < 3; i++ {
		frame := stdimage.NewPaletted(stdimage.Rect(0, 0, 16, 8), palette)
		frame.SetColorIndex(i, 0, 1)
		animation.Image = append(animation.Image, frame)
		animation.Delay = append(animation.Delay, 10)
	}
	path := filepath.Join(t.TempDir(), "anim.gif")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(file, animation); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	thumbnail, err := DecodeFileThumbnail(path, 8)
	if err != nil {
		t.Fatal(err)
	}
	if got := thumbnail.Bounds().Size(); got != stdimage.Pt(8, 4) {
		t.Fatalf("thumbnail size = %v, want (8,4)", got)
	}
}
