package image

// Color management. Photos that embed an ICC profile (Adobe RGB, Display P3,
// ProPhoto RGB...) or whose EXIF data marks them as Adobe RGB are converted
// to sRGB when decoded, since the viewer draws in sRGB. Only matrix profiles
// (three primaries and three tone curves) are handled: they cover the RGB
// working spaces that cameras and editors embed. Any other profile, and any
// profile close enough to sRGB, leaves the pixels unchanged.

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	stddraw "image"
	"image/color"
)

const (
	// maxICCProfileBytes bounds the profile read from a file. Matrix profiles
	// take a few kilobytes; larger ones carry lookup tables that are not used.
	maxICCProfileBytes = 4 << 20
	// colorMatrixShift is the fixed-point precision of the conversion matrix.
	colorMatrixShift = 12
	// maxColorMatrixRowWeight rejects nonsensical profiles and keeps the
	// fixed-point products of a 16-bit value within an int32.
	maxColorMatrixRowWeight = 7
	// Conversion work below this many pixels is not split across goroutines.
	colorConversionPixelsPerWorker = 1 << 18
)

// colorTransform converts 8-bit RGB pixels to sRGB: per-channel tone curve to
// 16-bit linear light, a 3x3 matrix to linear sRGB, then the sRGB curve.
type colorTransform struct {
	toLinear [3][256]uint16
	matrix   [9]int32 // Q12 fixed point, row major.
}

// xyzD50ToLinearSRGB converts PCS XYZ (D50) to linear sRGB, with the
// Bradford adaptation from D50 to the D65 white of sRGB.
var xyzD50ToLinearSRGB = [9]float64{
	3.1338561, -1.6168667, -0.4906146,
	-0.9787684, 1.9161415, 0.0334540,
	0.0719453, -0.2289914, 1.4052427,
}

// srgbEncodeTable maps 16-bit linear light to 8-bit sRGB.
var srgbEncodeTable = sync.OnceValue(func() *[65536]uint8 {
	var table [65536]uint8
	for i := range table {
		table[i] = uint8(math.Round(255 * srgbEncode(float64(i)/65535)))
	}
	return &table
})

func srgbEncode(linear float64) float64 {
	if linear <= 0.0031308 {
		return 12.92 * linear
	}
	return 1.055*math.Pow(linear, 1/2.4) - 0.055
}

// adobeRGBTransform converts Adobe RGB (1998), for photos that EXIF marks as
// such without embedding a profile. The primaries are those of Adobe's own
// profile, adapted to D50.
var adobeRGBTransform = sync.OnceValue(func() *colorTransform {
	gamma := func(x float64) float64 { return math.Pow(x, 563.0/256) }
	return newColorTransform(
		[3][3]float64{{0.60974, 0.31111, 0.01947}, {0.20528, 0.62567, 0.06087}, {0.14919, 0.06322, 0.74457}},
		[3]func(float64) float64{gamma, gamma, gamma},
	)
})

// newColorTransform builds the conversion from an RGB space given by the
// D50 XYZ of its red, green and blue primaries and its tone curves. It
// returns nil when the space is sRGB, within what 8 bits can show, or when
// the primaries are unusable.
func newColorTransform(primaries [3][3]float64, curves [3]func(float64) float64) *colorTransform {
	var combined [9]float64
	for row := range 3 {
		for column := range 3 {
			for k := range 3 {
				combined[3*row+column] += xyzD50ToLinearSRGB[3*row+k] * primaries[column][k]
			}
		}
	}
	transform := &colorTransform{}
	nearIdentity := true
	for row := range 3 {
		weight, sum := 0.0, 0.0
		for column := range 3 {
			value := combined[3*row+column]
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return nil
			}
			weight += math.Abs(value)
			sum += value
			identity := 0.0
			if row == column {
				identity = 1
			}
			if math.Abs(value-identity) > 0.003 {
				nearIdentity = false
			}
			transform.matrix[3*row+column] = int32(math.Round(value * (1 << colorMatrixShift)))
		}
		if weight > maxColorMatrixRowWeight {
			return nil
		}
		// Keep each row's rounded sum exact, so that white stays white.
		quantized := transform.matrix[3*row] + transform.matrix[3*row+1] + transform.matrix[3*row+2]
		transform.matrix[3*row+row] += int32(math.Round(sum*(1<<colorMatrixShift))) - quantized
	}

	encode := srgbEncodeTable()
	for channel, curve := range curves {
		for value := range 256 {
			linear := curve(float64(value) / 255)
			if math.IsNaN(linear) {
				return nil
			}
			linear = min(1, max(0, linear))
			transform.toLinear[channel][value] = uint16(math.Round(linear * 65535))
			if delta := int(encode[transform.toLinear[channel][value]]) - value; delta < -1 || delta > 1 {
				nearIdentity = false
			}
		}
	}
	if nearIdentity {
		return nil
	}
	return transform
}

// readColorTransform returns the conversion to sRGB of the image read by
// reader, or nil when it needs none. It rewinds reader to the start.
func readColorTransform(reader io.ReadSeeker, fileName string) *colorTransform {
	ext := strings.ToLower(filepath.Ext(fileName))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".tif", ".tiff":
	default:
		return nil
	}
	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	var profile, exif []byte
	switch ext {
	case ".jpg", ".jpeg":
		profile, exif = readJPEGColorSegments(reader)
	case ".png":
		profile = readPNGICCProfile(reader)
	case ".webp":
		profile = readWebPICCProfile(reader)
	default:
		profile = readTIFFICCProfile(reader)
	}
	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	if profile != nil {
		return parseICCProfile(profile)
	}
	if exifInteropIndex(exif) == "R03" {
		// DCF option file: Adobe RGB, as some cameras record it.
		return adobeRGBTransform()
	}
	return nil
}

// readJPEGColorSegments walks the JPEG markers up to the image data and
// returns the ICC profile, reassembled from its APP2 chunks, and the TIFF
// payload of the APP1 "Exif" segment.
func readJPEGColorSegments(reader io.Reader) (profile, exif []byte) {
	limited := io.LimitReader(reader, maxJPEGHeaderScan)
	var header [4]byte
	if _, err := io.ReadFull(limited, header[:2]); err != nil || header[0] != 0xFF || header[1] != 0xD8 {
		return nil, nil
	}
	var chunks [256][]byte
	chunkCount := 0
	for {
		if _, err := io.ReadFull(limited, header[:2]); err != nil || header[0] != 0xFF {
			break
		}
		marker := header[1]
		if marker == 0xFF { // Fill byte: the marker follows.
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // Image data or end.
			break
		}
		if _, err := io.ReadFull(limited, header[2:4]); err != nil {
			break
		}
		length := int(binary.BigEndian.Uint16(header[2:4])) - 2
		if length < 0 {
			break
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(limited, payload); err != nil {
			break
		}
		switch {
		case marker == 0xE1 && exif == nil && len(payload) > 14 && bytes.HasPrefix(payload, []byte("Exif\x00\x00")):
			exif = payload[6:]
		case marker == 0xE2 && len(payload) > 14 && bytes.HasPrefix(payload, []byte("ICC_PROFILE\x00")):
			sequence, count := int(payload[12]), int(payload[13])
			if sequence >= 1 && sequence <= count && (chunkCount == 0 || chunkCount == count) {
				chunkCount = count
				chunks[sequence] = payload[14:]
			}
		}
	}
	for sequence := 1; sequence <= chunkCount; sequence++ {
		if chunks[sequence] == nil {
			return nil, exif
		}
		profile = append(profile, chunks[sequence]...)
	}
	return profile, exif
}

// exifInteropIndex returns the interoperability index of an EXIF payload:
// "R98" for sRGB, "R03" for Adobe RGB.
func exifInteropIndex(segment []byte) string {
	tiff, ok := newTIFFReader(segment)
	if !ok {
		return ""
	}
	ifd0, ok := tiff.firstIFD()
	if !ok {
		return ""
	}
	exifIFD, ok := tiff.ifdTag(ifd0, 0x8769)
	if !ok {
		return ""
	}
	interopIFD, ok := tiff.ifdTag(exifIFD, 0xA005)
	if !ok {
		return ""
	}
	entry, ok := tiff.ifdEntry(interopIFD, 0x0001)
	if !ok || entry+12 > len(tiff.data) {
		return ""
	}
	return strings.TrimRight(string(tiff.data[entry+8:entry+12]), "\x00 ")
}

// ifdEntry returns the offset of a tag's 12-byte entry in an IFD.
func (t tiffReader) ifdEntry(ifd, tag int) (int, bool) {
	count, ok := t.u16(ifd)
	if !ok || count > 512 {
		return 0, false
	}
	for i := range count {
		entry := ifd + 2 + 12*i
		id, ok := t.u16(entry)
		if !ok {
			return 0, false
		}
		if id == tag {
			return entry, true
		}
	}
	return 0, false
}

// readPNGICCProfile returns the profile of a PNG's iCCP chunk.
func readPNGICCProfile(reader io.Reader) []byte {
	r := bufio.NewReader(reader)
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || string(header[:]) != "\x89PNG\r\n\x1a\n" {
		return nil
	}
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return nil
		}
		length := int64(binary.BigEndian.Uint32(header[:4]))
		switch string(header[4:]) {
		case "iCCP":
			if length > maxICCProfileBytes {
				return nil
			}
			data := make([]byte, length)
			if _, err := io.ReadFull(r, data); err != nil {
				return nil
			}
			// Profile name, NUL, compression method (0: zlib), profile.
			end := bytes.IndexByte(data, 0)
			if end < 0 || end+2 > len(data) || data[end+1] != 0 {
				return nil
			}
			inflater, err := zlib.NewReader(bytes.NewReader(data[end+2:]))
			if err != nil {
				return nil
			}
			profile, err := io.ReadAll(io.LimitReader(inflater, maxICCProfileBytes+1))
			if err != nil || len(profile) > maxICCProfileBytes {
				return nil
			}
			return profile
		case "IDAT", "IEND", "sRGB":
			return nil
		}
		if _, err := r.Discard(int(length) + 4); err != nil { // Data and CRC.
			return nil
		}
	}
}

// readWebPICCProfile returns the profile of an extended WebP's ICCP chunk,
// which must directly follow the VP8X chunk.
func readWebPICCProfile(reader io.Reader) []byte {
	r := bufio.NewReader(reader)
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || string(header[:4]) != "RIFF" || string(header[8:]) != "WEBP" {
		return nil
	}
	for {
		if _, err := io.ReadFull(r, header[:8]); err != nil {
			return nil
		}
		size := int64(binary.LittleEndian.Uint32(header[4:8]))
		switch string(header[:4]) {
		case "VP8X":
			if _, err := r.Discard(int(size + size&1)); err != nil {
				return nil
			}
		case "ICCP":
			if size > maxICCProfileBytes {
				return nil
			}
			profile := make([]byte, size)
			if _, err := io.ReadFull(r, profile); err != nil {
				return nil
			}
			return profile
		default:
			return nil
		}
	}
}

// readTIFFICCProfile returns the profile stored in the first IFD of a TIFF
// (tag 34675, InterColorProfile).
func readTIFFICCProfile(reader io.ReadSeeker) []byte {
	var header [8]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil
	}
	tiff, ok := newTIFFReader(header[:])
	if !ok {
		return nil
	}
	ifd, _ := tiff.firstIFD()
	if _, err := reader.Seek(int64(ifd), io.SeekStart); err != nil {
		return nil
	}
	var count [2]byte
	if _, err := io.ReadFull(reader, count[:]); err != nil {
		return nil
	}
	entries := make([]byte, 12*int(tiff.order.Uint16(count[:])))
	if _, err := io.ReadFull(reader, entries); err != nil {
		return nil
	}
	for entry := 0; entry+12 <= len(entries); entry += 12 {
		if tiff.order.Uint16(entries[entry:]) != 0x8773 {
			continue
		}
		size := int64(tiff.order.Uint32(entries[entry+4:]))
		offset := int64(tiff.order.Uint32(entries[entry+8:]))
		if size <= 4 || size > maxICCProfileBytes {
			return nil
		}
		if _, err := reader.Seek(offset, io.SeekStart); err != nil {
			return nil
		}
		profile := make([]byte, size)
		if _, err := io.ReadFull(reader, profile); err != nil {
			return nil
		}
		return profile
	}
	return nil
}

// parseICCProfile returns the conversion to sRGB described by an RGB matrix
// profile, or nil when the profile is of another kind or already sRGB.
func parseICCProfile(data []byte) *colorTransform {
	if len(data) < 132 {
		return nil
	}
	if size := int(binary.BigEndian.Uint32(data)); size >= 132 && size < len(data) {
		data = data[:size]
	}
	if string(data[16:20]) != "RGB " || string(data[20:24]) != "XYZ " {
		return nil
	}
	tagCount := int(binary.BigEndian.Uint32(data[128:]))
	if tagCount > 1024 || 132+12*tagCount > len(data) {
		return nil
	}
	tags := make(map[string][]byte, tagCount)
	for i := range tagCount {
		entry := data[132+12*i:]
		offset := uint64(binary.BigEndian.Uint32(entry[4:]))
		size := uint64(binary.BigEndian.Uint32(entry[8:]))
		if offset+size <= uint64(len(data)) {
			tags[string(entry[:4])] = data[offset : offset+size]
		}
	}

	var primaries [3][3]float64
	var curves [3]func(float64) float64
	for channel, name := range []string{"r", "g", "b"} {
		xyz, ok := parseICCXYZ(tags[name+"XYZ"])
		if !ok {
			return nil
		}
		curve, ok := parseICCCurve(tags[name+"TRC"])
		if !ok {
			return nil
		}
		primaries[channel], curves[channel] = xyz, curve
	}
	return newColorTransform(primaries, curves)
}

func iccFixed(data []byte) float64 {
	return float64(int32(binary.BigEndian.Uint32(data))) / 65536
}

// parseICCXYZ reads an XYZType tag.
func parseICCXYZ(tag []byte) ([3]float64, bool) {
	if len(tag) < 20 || string(tag[:4]) != "XYZ " {
		return [3]float64{}, false
	}
	return [3]float64{iccFixed(tag[8:]), iccFixed(tag[12:]), iccFixed(tag[16:])}, true
}

// parseICCCurve reads a curveType or parametricCurveType tag as a function
// from encoded to linear values, both in [0, 1].
func parseICCCurve(tag []byte) (func(float64) float64, bool) {
	if len(tag) < 12 {
		return nil, false
	}
	switch string(tag[:4]) {
	case "curv":
		count := int(binary.BigEndian.Uint32(tag[8:]))
		switch {
		case count == 0:
			return func(x float64) float64 { return x }, true
		case count == 1 && len(tag) >= 14:
			gamma := float64(binary.BigEndian.Uint16(tag[12:])) / 256
			return func(x float64) float64 { return math.Pow(x, gamma) }, true
		case count > 1 && len(tag) >= 12+2*count:
			table := make([]float64, count)
			for i := range table {
				table[i] = float64(binary.BigEndian.Uint16(tag[12+2*i:])) / 65535
			}
			return func(x float64) float64 {
				position := x * float64(count-1)
				index := min(count-2, int(position))
				fraction := position - float64(index)
				return table[index] + fraction*(table[index+1]-table[index])
			}, true
		}
	case "para":
		function := int(binary.BigEndian.Uint16(tag[8:]))
		parameterCounts := []int{1, 3, 4, 5, 7}
		if function >= len(parameterCounts) || len(tag) < 12+4*parameterCounts[function] {
			return nil, false
		}
		var p [7]float64
		for i := range parameterCounts[function] {
			p[i] = iccFixed(tag[12+4*i:])
		}
		g, a, b, c, d, e, f := p[0], p[1], p[2], p[3], p[4], p[5], p[6]
		power := func(base float64) float64 { return math.Pow(max(0, base), g) }
		switch function {
		case 0:
			return func(x float64) float64 { return power(x) }, true
		case 1:
			return func(x float64) float64 {
				if a != 0 && x >= -b/a {
					return power(a*x + b)
				}
				return 0
			}, true
		case 2:
			return func(x float64) float64 {
				if a != 0 && x >= -b/a {
					return power(a*x+b) + c
				}
				return c
			}, true
		case 3:
			return func(x float64) float64 {
				if x >= d {
					return power(a*x + b)
				}
				return c * x
			}, true
		default:
			return func(x float64) float64 {
				if x >= d {
					return power(a*x+b) + e
				}
				return c*x + f
			}, true
		}
	}
	return nil, false
}

// applyToDecoded converts the images a decode keeps: the preview of a
// preview decode, or the full image otherwise. Images shared between fields
// are converted once.
func (t *colorTransform) applyToDecoded(decoded *DecodedImage, maxDimension int) {
	seen := make(map[stddraw.Image]bool)
	convert := func(img stddraw.Image) {
		if img != nil && !seen[img] {
			seen[img] = true
			t.applyImage(img)
		}
	}
	convert(decoded.Preview)
	for _, frame := range decoded.AnimationPreviewFrames {
		convert(frame)
	}
	if maxDimension <= 0 || decoded.Preview == nil {
		convert(decoded.Image)
		for _, frame := range decoded.AnimationFrames {
			convert(frame)
		}
	}
	decoded.DecodeMethod += " +ICC"
}

// applyImage converts img in place. Pixel types other than RGBA, NRGBA and
// paletted images are left unchanged; after finishDecodedImage only those
// remain for RGB images.
func (t *colorTransform) applyImage(img stddraw.Image) {
	switch typed := img.(type) {
	case *stddraw.RGBA:
		t.convertPixels(typed.Pix, typed.Stride, typed.Rect.Dx(), typed.Rect.Dy(), true)
	case *stddraw.NRGBA:
		t.convertPixels(typed.Pix, typed.Stride, typed.Rect.Dx(), typed.Rect.Dy(), false)
	case *stddraw.Paletted:
		palette := make(color.Palette, len(typed.Palette))
		for i, entry := range typed.Palette {
			c := color.NRGBAModel.Convert(entry).(color.NRGBA)
			pixel := []byte{c.R, c.G, c.B, c.A}
			t.convertRow(pixel, false)
			palette[i] = color.NRGBA{R: pixel[0], G: pixel[1], B: pixel[2], A: pixel[3]}
		}
		typed.Palette = palette
	}
}

// convertPixels converts a pixel buffer, split across goroutines when large.
func (t *colorTransform) convertPixels(pix []byte, stride, width, height int, premultiplied bool) {
	if width <= 0 || height <= 0 {
		return
	}
	workers := min(runtime.GOMAXPROCS(0), max(1, width*height/colorConversionPixelsPerWorker), height)
	rowsPerWorker := (height + workers - 1) / workers
	var group sync.WaitGroup
	for start := 0; start < height; start += rowsPerWorker {
		end := min(height, start+rowsPerWorker)
		group.Go(func() {
			for y := start; y < end; y++ {
				t.convertRow(pix[y*stride:y*stride+4*width], premultiplied)
			}
		})
	}
	group.Wait()
}

// convertRow converts RGBA pixels in place; premultiplied tells whether the
// color channels are premultiplied by alpha.
func (t *colorTransform) convertRow(row []byte, premultiplied bool) {
	encode := srgbEncodeTable()
	m := &t.matrix
	toR, toG, toB := &t.toLinear[0], &t.toLinear[1], &t.toLinear[2]
	const rounding = 1 << (colorMatrixShift - 1)
	for i := 0; i+4 <= len(row); i += 4 {
		pixel := row[i : i+4 : i+4]
		alpha := uint32(pixel[3])
		if alpha == 0 {
			continue
		}
		r, g, b := uint32(pixel[0]), uint32(pixel[1]), uint32(pixel[2])
		if premultiplied && alpha != 255 {
			r = min(255, (r*255+alpha/2)/alpha)
			g = min(255, (g*255+alpha/2)/alpha)
			b = min(255, (b*255+alpha/2)/alpha)
		}
		lr, lg, lb := int32(toR[r]), int32(toG[g]), int32(toB[b])
		outR := encode[clampLinear((m[0]*lr+m[1]*lg+m[2]*lb+rounding)>>colorMatrixShift)]
		outG := encode[clampLinear((m[3]*lr+m[4]*lg+m[5]*lb+rounding)>>colorMatrixShift)]
		outB := encode[clampLinear((m[6]*lr+m[7]*lg+m[8]*lb+rounding)>>colorMatrixShift)]
		if premultiplied && alpha != 255 {
			outR = uint8((uint32(outR)*alpha + 127) / 255)
			outG = uint8((uint32(outG)*alpha + 127) / 255)
			outB = uint8((uint32(outB)*alpha + 127) / 255)
		}
		pixel[0], pixel[1], pixel[2] = outR, outG, outB
	}
}

func clampLinear(value int32) uint16 {
	return uint16(min(65535, max(0, value)))
}
