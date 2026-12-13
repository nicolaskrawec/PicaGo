package image

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"io"
	"time"
)

const minimumGIFFrameDelay = 10 * time.Millisecond

func decodeGIF(reader io.Reader, fileName, filePath string, options decodeOptions, exif []EXIFTag) (*DecodedImage, error) {
	maxDimension := options.maxDimension
	if options.firstFrameOnly && options.config != nil {
		return decodeGIFFirstFrame(reader, fileName, filePath, options, exif)
	}
	reader, err := checkGIFFrameBudget(reader)
	if err != nil {
		return nil, err
	}
	decoded, err := gif.DecodeAll(reader)
	if err != nil {
		return nil, err
	}
	width, height := decoded.Config.Width, decoded.Config.Height
	if width <= 0 || height <= 0 || len(decoded.Image) == 0 {
		return nil, ErrTooManyPixels
	}
	framePixels := int64(width) * int64(height)
	if framePixels > maxImagePixels || int64(len(decoded.Image)) > maxImagePixels/framePixels {
		return nil, ErrTooManyPixels
	}

	// For a preview, each composed frame is scaled down immediately, so the
	// full-size frames never coexist in memory.
	frames := composeGIFFrames(decoded, maxDimension)
	delays := make([]time.Duration, len(frames))
	for i := range delays {
		delay := time.Duration(decoded.Delay[i]) * 10 * time.Millisecond
		if delay < minimumGIFFrameDelay {
			delay = minimumGIFFrameDelay
		}
		delays[i] = delay
	}

	result := &DecodedImage{
		FileName: fileName, FilePath: filePath, DecodeMethod: "image/gif",
		Width: width, Height: height, HasTransparency: true, EXIF: exif,
		Image: frames[0], AnimationDelays: delays, AnimationLoopCount: decoded.LoopCount,
	}
	if maxDimension > 0 {
		result.AnimationPreviewFrames = frames
		result.Preview = frames[0]
	} else {
		result.AnimationFrames = frames
	}
	return result, nil
}

// checkGIFFrameBudget refuses a GIF whose frames would exceed maxImagePixels
// once decoded, and returns a reader positioned where decoding starts.
// gif.DecodeAll allocates every frame before returning, so a small, highly
// compressed file holding thousands of large frames would otherwise take tens
// of gigabytes before the frame count could be checked. A source that cannot
// seek is read into memory, within the file size limit, to be read twice.
func checkGIFFrameBudget(reader io.Reader) (io.Reader, error) {
	seeker, ok := reader.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(io.LimitReader(reader, maxImageFileBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxImageFileBytes {
			return nil, ErrFileTooLarge
		}
		seeker = bytes.NewReader(data)
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	if _, err := countGIFFrames(seeker); err != nil {
		return nil, err
	}
	if _, err := seeker.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	return seeker, nil
}

// countGIFFrames walks the block structure of a GIF without decompressing
// its frames. It returns ErrTooManyPixels as soon as the frames, each
// composed on the full canvas, exceed maxImagePixels. A malformed or
// truncated stream ends the count without an error: the decoder reports it,
// and it cannot decode more frames than were counted.
func countGIFFrames(reader io.Reader) (int64, error) {
	r := bufio.NewReader(reader)
	var header [13]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil
	}
	width := int64(binary.LittleEndian.Uint16(header[6:8]))
	height := int64(binary.LittleEndian.Uint16(header[8:10]))
	if width == 0 || height == 0 {
		return 0, nil
	}
	maxFrames := maxImagePixels / (width * height)
	if !skipGIFColorTable(r, header[10]) {
		return 0, nil
	}

	var frames int64
	for {
		block, err := r.ReadByte()
		if err != nil {
			return frames, nil
		}
		switch block {
		case 0x21: // Extension: a label, then data sub-blocks.
			if _, err := r.ReadByte(); err != nil || !skipGIFSubBlocks(r) {
				return frames, nil
			}
		case 0x2C: // Image descriptor, local color table, LZW data.
			frames++
			if frames > maxFrames {
				return frames, ErrTooManyPixels
			}
			var descriptor [9]byte
			if _, err := io.ReadFull(r, descriptor[:]); err != nil || !skipGIFColorTable(r, descriptor[8]) {
				return frames, nil
			}
			if _, err := r.ReadByte(); err != nil || !skipGIFSubBlocks(r) {
				return frames, nil
			}
		default: // Trailer (0x3B) or an unknown block.
			return frames, nil
		}
	}
}

// skipGIFColorTable skips the color table announced by a descriptor's flags.
func skipGIFColorTable(r *bufio.Reader, flags byte) bool {
	if flags&0x80 == 0 {
		return true
	}
	_, err := r.Discard(3 << ((flags & 0x07) + 1))
	return err == nil
}

// skipGIFSubBlocks skips data sub-blocks up to their zero-length terminator.
func skipGIFSubBlocks(r *bufio.Reader) bool {
	for {
		size, err := r.ReadByte()
		if err != nil {
			return false
		}
		if size == 0 {
			return true
		}
		if _, err := r.Discard(int(size)); err != nil {
			return false
		}
	}
}

// decodeGIFFirstFrame avoids decoding and composing every frame when only a
// still image is needed (thumbnails).
func decodeGIFFirstFrame(reader io.Reader, fileName, filePath string, options decodeOptions, exif []EXIFTag) (*DecodedImage, error) {
	frame, err := gif.Decode(reader)
	if err != nil {
		return nil, err
	}
	width, height := options.config.Width, options.config.Height
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(canvas, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)
	result := &DecodedImage{
		FileName: fileName, FilePath: filePath, DecodeMethod: "image/gif",
		Width: width, Height: height, HasTransparency: true, EXIF: exif,
		Image: canvas,
	}
	if options.maxDimension > 0 {
		result.Preview = makePreview(canvas, options.maxDimension)
	}
	return result, nil
}

// composeGIFFrames applies each frame's disposal and returns a snapshot of
// the canvas per frame. With maxDimension > 0 the snapshots are scaled to fit
// it; otherwise they are full-size copies.
func composeGIFFrames(source *gif.GIF, maxDimension int) []image.Image {
	bounds := image.Rect(0, 0, source.Config.Width, source.Config.Height)
	canvas := image.NewRGBA(bounds)
	frames := make([]image.Image, len(source.Image))

	for i, frame := range source.Image {
		var previous *image.RGBA
		if gifDisposal(source, i) == gif.DisposalPrevious {
			previous = cloneRGBA(canvas)
		}
		draw.Draw(canvas, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)
		if maxDimension > 0 && max(source.Config.Width, source.Config.Height) > maxDimension {
			frames[i] = makePreview(canvas, maxDimension)
		} else {
			frames[i] = cloneRGBA(canvas)
		}

		switch gifDisposal(source, i) {
		case gif.DisposalBackground:
			draw.Draw(canvas, frame.Bounds(), &image.Uniform{C: color.Transparent}, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			canvas = previous
		}
	}
	return frames
}

func gifDisposal(source *gif.GIF, frame int) byte {
	if frame < len(source.Disposal) {
		return source.Disposal[frame]
	}
	return gif.DisposalNone
}

func cloneRGBA(source *image.RGBA) *image.RGBA {
	clone := image.NewRGBA(source.Bounds())
	copy(clone.Pix, source.Pix)
	return clone
}
