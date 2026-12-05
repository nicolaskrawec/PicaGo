package jpegn

import (
	"bytes"
	"image"
	"image/color"
	stdjpeg "image/jpeg"
	"io"
	"testing"
)

func referenceTransform(src []byte, w, h, o int) ([]byte, int, int) {
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := make([]byte, dw*dh*4)
	for sy := 0; sy < h; sy++ {
		for sx := 0; sx < w; sx++ {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-sx, sy
			case 3:
				dx, dy = w-1-sx, h-1-sy
			case 4:
				dx, dy = sx, h-1-sy
			case 5:
				dx, dy = sy, sx
			case 6:
				dx, dy = h-1-sy, sx
			case 7:
				dx, dy = h-1-sy, w-1-sx
			case 8:
				dx, dy = sy, w-1-sx
			}
			copy(dst[(dy*dw+dx)*4:], src[(sy*w+sx)*4:(sy*w+sx)*4+4])
		}
	}
	return dst, dw, dh
}

func TestTransformMatchesPixelByPixelReference(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {3, 5}, {130, 67}, {64, 64}, {200, 129}, {97, 517}, {301, 1003}} {
		w, h := size[0], size[1]
		src := make([]byte, w*h*4)
		for i := range src {
			src[i] = byte(i*7 + i/5)
		}
		for o := 2; o <= 8; o++ {
			want, ww, wh := referenceTransform(src, w, h, o)
			d := &decoder{width: w, height: h, orientation: o, pixels: append([]byte(nil), src...)}
			d.transform()
			if d.width != ww || d.height != wh || !bytes.Equal(d.pixels, want) {
				t.Fatalf("%dx%d orientation %d differs", w, h, o)
			}
		}
	}
}

func TestUpsample422DoublesEachSample(t *testing.T) {
	for _, w := range []int{1, 3, 4, 7, 64, 101} {
		h, stride := 5, w+9
		pix := make([]byte, stride*h)
		for i := range pix {
			pix[i] = byte(i * 13)
		}
		c := component{width: w, height: h, stride: stride, pixels: pix}
		upsampleNearestNeighborScalar(&c, 2*w, h)
		for y := 0; y < h; y++ {
			for x := 0; x < 2*w; x++ {
				if c.pixels[y*c.stride+x] != pix[y*stride+x/2] {
					t.Fatalf("w=%d (%d,%d) differs", w, x, y)
				}
			}
		}
		if c.width != 2*w || c.height != h {
			t.Fatalf("size %dx%d", c.width, c.height)
		}
	}
}

// countingReader counts the bytes read from it.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestDecodeConfigSkipsLargeMetadataWithoutReadingTheImage(t *testing.T) {
	var encoded bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 31)
	}
	if err := stdjpeg.Encode(&encoded, img, &stdjpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	// A 40 KB EXIF segment pushes the frame header past the 16 KB prefix,
	// like a camera that embeds a thumbnail.
	exif := append([]byte{0xFF, 0xE1, 0, 0}, []byte("Exif\x00\x00")...)
	exif = append(exif, make([]byte, 40000)...)
	exif[2], exif[3] = byte((len(exif)-2)>>8), byte(len(exif)-2)
	data := append(append(append([]byte{}, encoded.Bytes()[:2]...), exif...), encoded.Bytes()[2:]...)

	reader := &countingReader{r: bytes.NewReader(data)}
	config, err := DecodeConfig(reader)
	if err != nil {
		t.Fatal(err)
	}
	if config.Width != 640 || config.Height != 480 || config.ColorModel != color.YCbCrModel {
		t.Fatalf("config = %dx%d %v", config.Width, config.Height, config.ColorModel)
	}
	if reader.n >= len(data) {
		t.Fatalf("read %d of %d bytes: the whole file was read", reader.n, len(data))
	}
}

func TestFusedConversionMatchesGenericUpsampling(t *testing.T) {
	defer func() { fusedConvertDisabled = false }()
	for _, size := range [][2]int{{333, 217}, {1001, 699}, {64, 1}} {
		img := image.NewRGBA(image.Rect(0, 0, size[0], size[1]))
		for i := range img.Pix {
			img.Pix[i] = byte(i*7 + i/13)
		}
		for _, sub := range []Subsampling{Subsample444, Subsample440, Subsample422, Subsample420} {
			for _, progressive := range []bool{false, true} {
				var encoded bytes.Buffer
				if err := Encode(&encoded, img, &EncodeOptions{Quality: 90, Subsampling: sub, Progressive: progressive}); err != nil {
					t.Fatal(err)
				}
				for _, denom := range []int{1, 2, 4} {
					options := &Options{ToRGBA: true, ScaleDenom: denom}
					fusedConvertDisabled = false
					fused, err := Decode(bytes.NewReader(encoded.Bytes()), options)
					if err != nil {
						t.Fatal(err)
					}
					fusedConvertDisabled = true
					generic, err := Decode(bytes.NewReader(encoded.Bytes()), options)
					if err != nil {
						t.Fatal(err)
					}
					a, b := fused.(*image.RGBA), generic.(*image.RGBA)
					if a.Rect != b.Rect || !bytes.Equal(a.Pix, b.Pix) {
						t.Fatalf("%v subsampling %d progressive %v denom %d: fused output differs", size, sub, progressive, denom)
					}
				}
			}
		}
	}
}
