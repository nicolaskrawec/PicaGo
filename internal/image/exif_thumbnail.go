package image

import (
	"bytes"
	"encoding/binary"
	stddraw "image"
	"io"
	"math"

	"github.com/gen2brain/jpegn"
	xdraw "golang.org/x/image/draw"
)

const (
	// The EXIF segment holding the thumbnail is at most 64 KiB and starts
	// right after the JPEG header, so only the beginning of the file is read.
	maxEXIFSegmentBytes = 65535
	// Stop looking for the EXIF segment after this many header bytes.
	maxJPEGHeaderScan = 256 * 1024
	// Near-black threshold (0-255 luminance) for letterbox bars added by
	// cameras that store a 4:3 thumbnail of a 3:2 photo.
	letterboxLuminance = 24
)

// embeddedJPEGThumbnail returns the small preview most cameras store in the
// EXIF data of a JPEG (IFD1). It reads only the header, typically under
// 64 KiB, instead of decoding the full image: about 3 ms instead of 100 ms
// for a 24-megapixel photo, and a single short read on a hard disk.
//
// The result is cropped or stretched to the proportions of the main image
// (width x height, before EXIF orientation), then oriented like the main
// image. It returns false when no usable thumbnail exists or when it is
// smaller than minLongest pixels.
func embeddedJPEGThumbnail(reader io.ReadSeeker, width, height, minLongest int) (stddraw.Image, bool) {
	if width <= 0 || height <= 0 {
		return nil, false
	}
	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		return nil, false
	}
	segment, ok := readEXIFSegment(reader)
	if !ok {
		return nil, false
	}
	thumbnail, ok := decodeIFD1Thumbnail(segment)
	if !ok {
		return nil, false
	}
	thumbnail = matchAspectRatio(thumbnail, float64(width)/float64(height))
	if thumbnail == nil || max(thumbnail.Bounds().Dx(), thumbnail.Bounds().Dy()) < minLongest {
		return nil, false
	}
	return applyEXIFOrientation(thumbnail, exifOrientation(segment)), true
}

// readEXIFSegment walks the JPEG markers up to the image data and returns
// the TIFF payload of the APP1 "Exif" segment.
func readEXIFSegment(reader io.Reader) ([]byte, bool) {
	limited := io.LimitReader(reader, maxJPEGHeaderScan)
	var header [4]byte
	if _, err := io.ReadFull(limited, header[:2]); err != nil || header[0] != 0xFF || header[1] != 0xD8 {
		return nil, false
	}
	for {
		if _, err := io.ReadFull(limited, header[:2]); err != nil || header[0] != 0xFF {
			return nil, false
		}
		marker := header[1]
		if marker == 0xFF { // Fill byte: the marker follows.
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // Image data or end: no EXIF.
			return nil, false
		}
		if _, err := io.ReadFull(limited, header[2:4]); err != nil {
			return nil, false
		}
		length := int(binary.BigEndian.Uint16(header[2:4])) - 2
		if length < 0 {
			return nil, false
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(limited, payload); err != nil {
			return nil, false
		}
		if marker == 0xE1 && len(payload) > 14 && bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
			return payload[6:], true
		}
	}
}

// tiffReader reads integers from a TIFF structure in its declared byte order.
type tiffReader struct {
	data  []byte
	order binary.ByteOrder
}

func newTIFFReader(data []byte) (tiffReader, bool) {
	if len(data) < 8 {
		return tiffReader{}, false
	}
	switch string(data[:2]) {
	case "II":
		return tiffReader{data: data, order: binary.LittleEndian}, true
	case "MM":
		return tiffReader{data: data, order: binary.BigEndian}, true
	}
	return tiffReader{}, false
}

func (t tiffReader) u16(offset int) (int, bool) {
	if offset < 0 || offset+2 > len(t.data) {
		return 0, false
	}
	return int(t.order.Uint16(t.data[offset:])), true
}

func (t tiffReader) u32(offset int) (int, bool) {
	if offset < 0 || offset+4 > len(t.data) {
		return 0, false
	}
	return int(t.order.Uint32(t.data[offset:])), true
}

// ifdTag returns the value of a SHORT or LONG tag stored in the entry itself.
func (t tiffReader) ifdTag(ifd, tag int) (int, bool) {
	count, ok := t.u16(ifd)
	if !ok || count > 512 {
		return 0, false
	}
	for i := 0; i < count; i++ {
		entry := ifd + 2 + 12*i
		id, ok := t.u16(entry)
		if !ok {
			return 0, false
		}
		if id != tag {
			continue
		}
		kind, _ := t.u16(entry + 2)
		switch kind {
		case 3: // SHORT
			return t.u16(entry + 8)
		case 4: // LONG
			return t.u32(entry + 8)
		}
		return 0, false
	}
	return 0, false
}

// nextIFD returns the offset of the IFD following the one at ifd.
func (t tiffReader) nextIFD(ifd int) (int, bool) {
	count, ok := t.u16(ifd)
	if !ok {
		return 0, false
	}
	next, ok := t.u32(ifd + 2 + 12*count)
	return next, ok && next > 0
}

func (t tiffReader) firstIFD() (int, bool) {
	return t.u32(4)
}

// decodeIFD1Thumbnail decodes the JPEG referenced by IFD1, the thumbnail
// directory that follows the main image's IFD0.
func decodeIFD1Thumbnail(segment []byte) (stddraw.Image, bool) {
	tiff, ok := newTIFFReader(segment)
	if !ok {
		return nil, false
	}
	ifd0, ok := tiff.firstIFD()
	if !ok {
		return nil, false
	}
	ifd1, ok := tiff.nextIFD(ifd0)
	if !ok {
		return nil, false
	}
	offset, okOffset := tiff.ifdTag(ifd1, 0x0201) // JPEGInterchangeFormat
	length, okLength := tiff.ifdTag(ifd1, 0x0202) // JPEGInterchangeFormatLength
	if !okOffset || !okLength || length <= 0 || offset <= 0 || offset+length > len(segment) {
		return nil, false
	}
	data := segment[offset : offset+length]
	config, err := jpegn.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 16 || config.Height < 16 || config.Width > 2048 || config.Height > 2048 {
		return nil, false
	}
	thumbnail, err := jpegn.Decode(bytes.NewReader(data), &jpegn.Options{ToRGBA: true})
	if err != nil {
		return nil, false
	}
	return thumbnail, true
}

// exifOrientation reads the Orientation tag of IFD0 (1 when absent).
func exifOrientation(segment []byte) int {
	tiff, ok := newTIFFReader(segment)
	if !ok {
		return 1
	}
	ifd0, ok := tiff.firstIFD()
	if !ok {
		return 1
	}
	orientation, ok := tiff.ifdTag(ifd0, 0x0112)
	if !ok || orientation < 1 || orientation > 8 {
		return 1
	}
	return orientation
}

// matchAspectRatio gives the thumbnail the main image's proportions. Some
// cameras pad a 3:2 photo with black bars to fill a 4:3 thumbnail; those bars
// are cropped. Others squeeze the photo into 4:3; that is stretched back.
func matchAspectRatio(img stddraw.Image, aspect float64) stddraw.Image {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 || aspect <= 0 {
		return nil
	}
	current := float64(width) / float64(height)
	if math.Abs(current-aspect)/aspect < 0.02 {
		return img
	}
	var crop stddraw.Rectangle
	if current < aspect {
		// Too tall: bars, if any, are above and below.
		cropHeight := int(math.Round(float64(width) / aspect))
		top := (height - cropHeight) / 2
		crop = stddraw.Rect(bounds.Min.X, bounds.Min.Y+top, bounds.Max.X, bounds.Min.Y+top+cropHeight)
	} else {
		cropWidth := int(math.Round(float64(height) * aspect))
		left := (width - cropWidth) / 2
		crop = stddraw.Rect(bounds.Min.X+left, bounds.Min.Y, bounds.Min.X+left+cropWidth, bounds.Max.Y)
	}
	if crop.Empty() {
		return nil
	}
	if outsideIsDark(img, crop) {
		cropped := stddraw.NewRGBA(stddraw.Rect(0, 0, crop.Dx(), crop.Dy()))
		xdraw.Draw(cropped, cropped.Bounds(), img, crop.Min, xdraw.Src)
		return cropped
	}
	// No bars: the camera squeezed the picture. Restore its proportions.
	targetWidth, targetHeight := width, int(math.Round(float64(width)/aspect))
	if current > aspect {
		targetWidth, targetHeight = int(math.Round(float64(height)*aspect)), height
	}
	stretched := stddraw.NewRGBA(stddraw.Rect(0, 0, max(1, targetWidth), max(1, targetHeight)))
	xdraw.ApproxBiLinear.Scale(stretched, stretched.Bounds(), img, bounds, xdraw.Src, nil)
	return stretched
}

// outsideIsDark reports whether every pixel of img outside keep is close to
// black, i.e. the area outside keep is letterboxing.
func outsideIsDark(img stddraw.Image, keep stddraw.Rectangle) bool {
	bounds := img.Bounds()
	if rgba, ok := img.(*stddraw.RGBA); ok {
		return rgbaOutsideIsDark(rgba, keep)
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if (stddraw.Point{X: x, Y: y}).In(keep) {
				x = keep.Max.X - 1 // Skip the kept span of this row.
				continue
			}
			r, g, b, _ := img.At(x, y).RGBA()
			luminance := (299*r + 587*g + 114*b) / 1000 >> 8
			if luminance > letterboxLuminance {
				return false
			}
		}
	}
	return true
}

// rgbaOutsideIsDark is outsideIsDark reading the pixel buffer directly.
func rgbaOutsideIsDark(img *stddraw.RGBA, keep stddraw.Rectangle) bool {
	bounds := img.Bounds()
	keep = keep.Intersect(bounds)
	dark := func(pixels []byte) bool {
		for i := 0; i+3 < len(pixels); i += 4 {
			luminance := (299*uint32(pixels[i]) + 587*uint32(pixels[i+1]) + 114*uint32(pixels[i+2])) / 1000
			if luminance > letterboxLuminance {
				return false
			}
		}
		return true
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		row := img.Pix[img.PixOffset(bounds.Min.X, y) : img.PixOffset(bounds.Min.X, y)+4*bounds.Dx()]
		if y < keep.Min.Y || y >= keep.Max.Y || keep.Empty() {
			if !dark(row) {
				return false
			}
			continue
		}
		left := 4 * (keep.Min.X - bounds.Min.X)
		right := 4 * (keep.Max.X - bounds.Min.X)
		if !dark(row[:left]) || !dark(row[right:]) {
			return false
		}
	}
	return true
}

// applyEXIFOrientation rotates and mirrors img as EXIF orientation 1-8
// requires, so the thumbnail matches the auto-rotated main image.
func applyEXIFOrientation(img stddraw.Image, orientation int) stddraw.Image {
	if orientation <= 1 || orientation > 8 {
		return img
	}
	if rgba, ok := img.(*stddraw.RGBA); ok {
		return orientRGBA(rgba, orientation)
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	outWidth, outHeight := width, height
	if orientation >= 5 {
		outWidth, outHeight = height, width
	}
	out := stddraw.NewRGBA(stddraw.Rect(0, 0, outWidth, outHeight))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			var dx, dy int
			switch orientation {
			case 2: // Mirror horizontally.
				dx, dy = width-1-x, y
			case 3: // Rotate 180°.
				dx, dy = width-1-x, height-1-y
			case 4: // Mirror vertically.
				dx, dy = x, height-1-y
			case 5: // Transpose.
				dx, dy = y, x
			case 6: // Rotate 90° clockwise.
				dx, dy = height-1-y, x
			case 7: // Transverse.
				dx, dy = height-1-y, width-1-x
			case 8: // Rotate 90° counter-clockwise.
				dx, dy = y, width-1-x
			}
			out.Set(dx, dy, img.At(bounds.Min.X+x, bounds.Min.Y+y))
		}
	}
	return out
}

// orientRGBA is applyEXIFOrientation moving whole pixels between buffers.
func orientRGBA(img *stddraw.RGBA, orientation int) *stddraw.RGBA {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	outWidth, outHeight := width, height
	if orientation >= 5 {
		outWidth, outHeight = height, width
	}
	out := stddraw.NewRGBA(stddraw.Rect(0, 0, outWidth, outHeight))
	for y := 0; y < height; y++ {
		src := img.Pix[img.PixOffset(bounds.Min.X, bounds.Min.Y+y):]
		for x := 0; x < width; x++ {
			var dx, dy int
			switch orientation {
			case 2:
				dx, dy = width-1-x, y
			case 3:
				dx, dy = width-1-x, height-1-y
			case 4:
				dx, dy = x, height-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = height-1-y, x
			case 7:
				dx, dy = height-1-y, width-1-x
			case 8:
				dx, dy = y, width-1-x
			}
			copy(out.Pix[dy*out.Stride+4*dx:dy*out.Stride+4*dx+4], src[4*x:4*x+4])
		}
	}
	return out
}
