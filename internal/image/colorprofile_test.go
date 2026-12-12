package image

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	stdimage "image"
	"image/color"
	"math"
	"strings"
	"testing"
)

var (
	adobeRGBPrimaries = [3][3]float64{{0.60974, 0.31111, 0.01947}, {0.20528, 0.62567, 0.06087}, {0.14919, 0.06322, 0.74457}}
	srgbPrimaries     = [3][3]float64{{0.4360747, 0.2225045, 0.0139322}, {0.3850649, 0.7168786, 0.0971045}, {0.1430804, 0.0606169, 0.7141733}}
)

func iccFixedBytes(value float64) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(int32(math.Round(value*65536))))
}

// buildMatrixProfile builds an RGB matrix ICC profile whose three channels
// share one tone curve tag.
func buildMatrixProfile(primaries [3][3]float64, curve []byte) []byte {
	type tag struct {
		signature string
		data      []byte
	}
	var tags []tag
	for channel, name := range []string{"r", "g", "b"} {
		xyz := []byte("XYZ \x00\x00\x00\x00")
		for _, value := range primaries[channel] {
			xyz = append(xyz, iccFixedBytes(value)...)
		}
		tags = append(tags, tag{name + "XYZ", xyz})
	}
	for _, name := range []string{"r", "g", "b"} {
		tags = append(tags, tag{name + "TRC", curve})
	}

	header := make([]byte, 128)
	copy(header[12:], "mntr")
	copy(header[16:], "RGB ")
	copy(header[20:], "XYZ ")
	copy(header[36:], "acsp")
	table := binary.BigEndian.AppendUint32(nil, uint32(len(tags)))
	var data []byte
	offset := 128 + 4 + 12*len(tags)
	for _, entry := range tags {
		table = append(table, entry.signature...)
		table = binary.BigEndian.AppendUint32(table, uint32(offset+len(data)))
		table = binary.BigEndian.AppendUint32(table, uint32(len(entry.data)))
		data = append(data, entry.data...)
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
	}
	profile := append(append(header, table...), data...)
	binary.BigEndian.PutUint32(profile, uint32(len(profile)))
	return profile
}

func gammaCurveTag(gamma float64) []byte {
	curve := []byte("curv\x00\x00\x00\x00\x00\x00\x00\x01")
	return binary.BigEndian.AppendUint16(curve, uint16(math.Round(gamma*256)))
}

func srgbCurveTag() []byte {
	curve := []byte("para\x00\x00\x00\x00\x00\x03\x00\x00")
	for _, value := range []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.04045} {
		curve = append(curve, iccFixedBytes(value)...)
	}
	return curve
}

func adobeRGBProfile() []byte {
	return buildMatrixProfile(adobeRGBPrimaries, gammaCurveTag(563.0/256))
}

// referenceAdobeToSRGB converts one Adobe RGB color with floating point.
func referenceAdobeToSRGB(rgb [3]uint8) [3]uint8 {
	var linear [3]float64
	for i, value := range rgb {
		linear[i] = math.Pow(float64(value)/255, 563.0/256)
	}
	var result [3]uint8
	for row := range 3 {
		var xyz float64
		for k := range 3 {
			var sum float64
			for column := range 3 {
				sum += adobeRGBPrimaries[column][k] * linear[column]
			}
			xyz += xyzD50ToLinearSRGB[3*row+k] * sum
		}
		result[row] = uint8(math.Round(255 * srgbEncode(min(1, max(0, xyz)))))
	}
	return result
}

func TestSRGBProfileNeedsNoConversion(t *testing.T) {
	if transform := parseICCProfile(buildMatrixProfile(srgbPrimaries, srgbCurveTag())); transform != nil {
		t.Fatal("an sRGB profile produced a conversion")
	}
}

func TestAdobeRGBProfileMatchesFloatingPointConversion(t *testing.T) {
	transform := parseICCProfile(adobeRGBProfile())
	if transform == nil {
		t.Fatal("Adobe RGB profile produced no conversion")
	}
	for r := 0; r < 256; r += 15 {
		for g := 0; g < 256; g += 15 {
			for b := 0; b < 256; b += 15 {
				pixel := []byte{uint8(r), uint8(g), uint8(b), 255}
				transform.convertRow(pixel, true)
				want := referenceAdobeToSRGB([3]uint8{uint8(r), uint8(g), uint8(b)})
				for i := range 3 {
					if delta := int(pixel[i]) - int(want[i]); delta < -1 || delta > 1 {
						t.Fatalf("(%d,%d,%d) -> %v, want %v", r, g, b, pixel[:3], want)
					}
				}
			}
		}
	}
	white := []byte{255, 255, 255, 255}
	transform.convertRow(white, true)
	if !bytes.Equal(white, []byte{255, 255, 255, 255}) {
		t.Fatalf("white -> %v", white)
	}
	if adobeRGBTransform().matrix != transform.matrix {
		t.Fatal("built-in Adobe RGB conversion differs from the profile's")
	}
}

func TestColorConversionKeepsAlphaAndPremultiplication(t *testing.T) {
	transform := parseICCProfile(adobeRGBProfile())
	opaque := []byte{200, 100, 50, 255}
	transform.convertRow(opaque, false)
	premultiplied := []byte{100, 50, 25, 128}
	transform.convertRow(premultiplied, true)
	for i := range 3 {
		want := (int(opaque[i])*128 + 127) / 255
		if delta := int(premultiplied[i]) - want; delta < -1 || delta > 1 {
			t.Fatalf("premultiplied channel %d = %d, want %d", i, premultiplied[i], want)
		}
	}
	if premultiplied[3] != 128 {
		t.Fatalf("alpha changed to %d", premultiplied[3])
	}
	transparent := []byte{0, 0, 0, 0}
	transform.convertRow(transparent, true)
	if !bytes.Equal(transparent, []byte{0, 0, 0, 0}) {
		t.Fatalf("transparent pixel -> %v", transparent)
	}
}

// insertJPEGSegment inserts a marker segment right after the SOI marker.
func insertJPEGSegment(jpegData []byte, marker byte, payload []byte) []byte {
	segment := []byte{0xFF, marker}
	segment = binary.BigEndian.AppendUint16(segment, uint16(len(payload)+2))
	segment = append(segment, payload...)
	return append(append(append([]byte{}, jpegData[:2]...), segment...), jpegData[2:]...)
}

func withICCProfile(jpegData, profile []byte) []byte {
	return insertJPEGSegment(jpegData, 0xE2, append([]byte("ICC_PROFILE\x00\x01\x01"), profile...))
}

// withInteropIndex adds an EXIF segment holding only an interoperability
// index ("R98" for sRGB, "R03" for Adobe RGB).
func withInteropIndex(jpegData []byte, index string) []byte {
	// Each IFD holds one 12-byte entry with a 4-byte value: 18 bytes.
	ifd := func(tag, kind uint16, count uint32, value []byte) []byte {
		entry := binary.LittleEndian.AppendUint16(nil, 1)
		entry = binary.LittleEndian.AppendUint16(entry, tag)
		entry = binary.LittleEndian.AppendUint16(entry, kind)
		entry = binary.LittleEndian.AppendUint32(entry, count)
		entry = append(entry, value...)
		return binary.LittleEndian.AppendUint32(entry, 0)
	}
	tiff := []byte("II*\x00\x08\x00\x00\x00")
	tiff = append(tiff, ifd(0x8769, 4, 1, binary.LittleEndian.AppendUint32(nil, 26))...) // IFD0 -> Exif IFD.
	tiff = append(tiff, ifd(0xA005, 4, 1, binary.LittleEndian.AppendUint32(nil, 44))...) // Exif -> Interop IFD.
	tiff = append(tiff, ifd(0x0001, 2, 4, []byte((index + "\x00")[:4]))...)
	return insertJPEGSegment(jpegData, 0xE1, append([]byte("Exif\x00\x00"), tiff...))
}

func centerPixel(t *testing.T, img stdimage.Image) [3]uint8 {
	t.Helper()
	bounds := img.Bounds()
	r, g, b, _ := img.At((bounds.Min.X+bounds.Max.X)/2, (bounds.Min.Y+bounds.Max.Y)/2).RGBA()
	return [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
}

func TestDecodeConvertsJPEGWithAdobeRGBToSRGB(t *testing.T) {
	plain := encodeJPEG(t, solidImage(32, 32, color.RGBA{R: 60, G: 140, B: 200, A: 255}))
	reference, err := DecodeBytes(plain, "plain.jpg", "plain.jpg")
	if err != nil {
		t.Fatal(err)
	}
	source := centerPixel(t, reference.Image)
	want := referenceAdobeToSRGB(source)
	if want == source {
		t.Fatalf("test color %v is the same in both spaces", source)
	}

	cases := map[string][]byte{
		"embedded profile": withICCProfile(plain, adobeRGBProfile()),
		"EXIF R03":         withInteropIndex(plain, "R03"),
	}
	for name, data := range cases {
		decoded, err := DecodeBytes(data, "photo.jpg", "photo.jpg")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := centerPixel(t, decoded.Image)
		for i := range 3 {
			if delta := int(got[i]) - int(want[i]); delta < -1 || delta > 1 {
				t.Fatalf("%s: pixel %v, want %v (source %v)", name, got, want, source)
			}
		}
		if !strings.Contains(decoded.DecodeMethod, "+ICC") {
			t.Fatalf("%s: decode method %q does not mention the conversion", name, decoded.DecodeMethod)
		}

		thumbnail, err := DecodeFileThumbnail(writeTemp(t, "photo.jpg", data), 16)
		if err != nil {
			t.Fatalf("%s thumbnail: %v", name, err)
		}
		if got := centerPixel(t, thumbnail); got != centerPixel(t, decoded.Image) {
			t.Fatalf("%s: thumbnail pixel %v, image pixel %v", name, got, centerPixel(t, decoded.Image))
		}
	}

	for name, data := range map[string][]byte{
		"sRGB profile": withICCProfile(plain, buildMatrixProfile(srgbPrimaries, srgbCurveTag())),
		"EXIF R98":     withInteropIndex(plain, "R98"),
	} {
		decoded, err := DecodeBytes(data, "photo.jpg", "photo.jpg")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := centerPixel(t, decoded.Image); got != source || strings.Contains(decoded.DecodeMethod, "+ICC") {
			t.Fatalf("%s: pixel %v (%s), want unchanged %v", name, got, decoded.DecodeMethod, source)
		}
	}
}

// withPNGChunk inserts a chunk right after the IHDR chunk.
func withPNGChunk(pngData []byte, kind string, payload []byte) []byte {
	const ihdrEnd = 8 + 8 + 13 + 4
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))
	chunk = append(chunk, kind...)
	chunk = append(chunk, payload...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	return append(append(append([]byte{}, pngData[:ihdrEnd]...), chunk...), pngData[ihdrEnd:]...)
}

func TestDecodeConvertsPNGWithICCProfile(t *testing.T) {
	source := [3]uint8{60, 140, 200}
	plain := encodePNG(t, solidImage(8, 8, color.RGBA{R: source[0], G: source[1], B: source[2], A: 255}))
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	_, _ = writer.Write(adobeRGBProfile())
	_ = writer.Close()
	data := withPNGChunk(plain, "iCCP", append([]byte("Adobe RGB\x00\x00"), compressed.Bytes()...))

	for _, maxDimension := range []int{0, 4} {
		decoded, err := decodeFromReader(bytes.NewReader(data), "image.png", "image.png", maxDimension)
		if err != nil {
			t.Fatal(err)
		}
		img := decoded.Image
		if maxDimension > 0 {
			img = decoded.Preview
		}
		want := referenceAdobeToSRGB(source)
		if got := centerPixel(t, img); got != want {
			t.Fatalf("maxDimension %d: pixel %v, want %v", maxDimension, got, want)
		}
	}
}

func TestUnusableProfilesAreIgnored(t *testing.T) {
	cmyk := adobeRGBProfile()
	copy(cmyk[16:], "CMYK")
	truncated := adobeRGBProfile()[:140]
	for name, profile := range map[string][]byte{"CMYK": cmyk, "truncated": truncated, "empty": nil} {
		if parseICCProfile(profile) != nil {
			t.Fatalf("%s profile produced a conversion", name)
		}
	}
}

// BenchmarkColorConversion converts an opaque 24-megapixel photo.
func BenchmarkColorConversion(b *testing.B) {
	transform := adobeRGBTransform()
	img := stdimage.NewRGBA(stdimage.Rect(0, 0, 6000, 4000))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	b.SetBytes(int64(len(img.Pix)))
	for b.Loop() {
		transform.applyImage(img)
	}
}
