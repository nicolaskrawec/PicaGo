package image

import (
	"bytes"
	"encoding/binary"
	"errors"
	stdimage "image"
	"image/color"
	"image/gif"
	"io"
	"testing"
	"time"
)

// gifWithEmptyFrames builds a GIF whose frames cover the whole canvas but
// hold no image data: decoding it would allocate each frame before failing.
func gifWithEmptyFrames(width, height uint16, frames int) []byte {
	var data bytes.Buffer
	data.WriteString("GIF89a")
	_ = binary.Write(&data, binary.LittleEndian, [2]uint16{width, height})
	data.Write([]byte{0x80, 0, 0, 0, 0, 0, 255, 255, 255}) // Two-color table.
	for range frames {
		data.WriteByte(0x2C)
		_ = binary.Write(&data, binary.LittleEndian, [4]uint16{0, 0, width, height})
		data.Write([]byte{0, 2, 0}) // No local table, LZW size, no data.
	}
	data.WriteByte(0x3B)
	return data.Bytes()
}

func TestDecodeGIFRefusesTooManyFramesBeforeDecoding(t *testing.T) {
	// 10000 x 10000 is exactly maxImagePixels: a second frame exceeds it.
	data := gifWithEmptyFrames(10000, 10000, 2)
	if _, err := DecodeBytes(data, "bomb.gif", "bomb.gif"); !errors.Is(err, ErrTooManyPixels) {
		t.Fatalf("DecodeBytes error = %v, want ErrTooManyPixels", err)
	}
	unseekable := struct{ io.Reader }{bytes.NewReader(data)}
	if _, err := decodeFromReader(unseekable, "bomb.gif", "bomb.gif", 0); !errors.Is(err, ErrTooManyPixels) {
		t.Fatalf("unseekable decode error = %v, want ErrTooManyPixels", err)
	}
}

func TestCountGIFFramesSkipsExtensionsAndColorTables(t *testing.T) {
	animation := &gif.GIF{LoopCount: 3, Config: stdimage.Config{Width: 4, Height: 4}}
	palettes := []color.Palette{
		{color.Black, color.White},
		{color.Black, color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}},
		{color.Transparent, color.White},
	}
	for _, palette := range palettes {
		animation.Image = append(animation.Image, stdimage.NewPaletted(stdimage.Rect(0, 0, 4, 4), palette))
		animation.Delay = append(animation.Delay, 4)
		animation.Disposal = append(animation.Disposal, gif.DisposalBackground)
	}
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, animation); err != nil {
		t.Fatal(err)
	}
	frames, err := countGIFFrames(bytes.NewReader(data.Bytes()))
	if err != nil || frames != 3 {
		t.Fatalf("countGIFFrames = %d, %v; want 3, nil", frames, err)
	}

	unseekable := struct{ io.Reader }{bytes.NewReader(data.Bytes())}
	decoded, err := decodeFromReader(unseekable, "animated.gif", "animated.gif", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded.AnimationFrames) != 3 {
		t.Fatalf("unseekable decode frames = %d, want 3", len(decoded.AnimationFrames))
	}
}

func TestComposeGIFFramesHonorsDisposal(t *testing.T) {
	palette := color.Palette{color.Transparent, color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}, color.RGBA{G: 255, A: 255}}
	fullRed := imageWithIndexes(stdimage.Rect(0, 0, 2, 1), palette, []uint8{1, 1})
	leftBlue := imageWithIndexes(stdimage.Rect(0, 0, 1, 1), palette, []uint8{2})
	rightGreen := imageWithIndexes(stdimage.Rect(1, 0, 2, 1), palette, []uint8{3})

	source := &gif.GIF{
		Image:    []*stdimage.Paletted{fullRed, leftBlue, rightGreen},
		Disposal: []byte{gif.DisposalNone, gif.DisposalPrevious, gif.DisposalNone},
		Config:   stdimage.Config{Width: 2, Height: 1},
	}
	frames := composeGIFFrames(source, 0)
	assertRGBA(t, frames[1].At(0, 0), color.RGBA{B: 255, A: 255})
	assertRGBA(t, frames[1].At(1, 0), color.RGBA{R: 255, A: 255})
	assertRGBA(t, frames[2].At(0, 0), color.RGBA{R: 255, A: 255})
	assertRGBA(t, frames[2].At(1, 0), color.RGBA{G: 255, A: 255})

	source.Image = []*stdimage.Paletted{fullRed, rightGreen}
	source.Disposal = []byte{gif.DisposalBackground, gif.DisposalNone}
	frames = composeGIFFrames(source, 0)
	assertRGBA(t, frames[1].At(0, 0), color.RGBA{})
}

func TestDecodeAnimatedGIFRetainsFramesAndTiming(t *testing.T) {
	palette := color.Palette{color.Black, color.White}
	animation := &gif.GIF{
		Image: []*stdimage.Paletted{
			imageWithIndexes(stdimage.Rect(0, 0, 1, 1), palette, []uint8{0}),
			imageWithIndexes(stdimage.Rect(0, 0, 1, 1), palette, []uint8{1}),
		},
		Delay:     []int{0, 7},
		LoopCount: 2,
		Config:    stdimage.Config{Width: 1, Height: 1, ColorModel: palette},
	}
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, animation); err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeBytes(data.Bytes(), "animated.gif", "animated.gif")
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded.AnimationFrames) != 2 || decoded.AnimationLoopCount != 2 {
		t.Fatalf("unexpected animation metadata: frames=%d loops=%d", len(decoded.AnimationFrames), decoded.AnimationLoopCount)
	}
	if got := decoded.AnimationDelays; got[0] != minimumGIFFrameDelay || got[1] != 70*time.Millisecond {
		t.Fatalf("unexpected delays: %v", got)
	}
}

func imageWithIndexes(bounds stdimage.Rectangle, palette color.Palette, indexes []uint8) *stdimage.Paletted {
	result := stdimage.NewPaletted(bounds, palette)
	copy(result.Pix, indexes)
	return result
}

func assertRGBA(t *testing.T, got color.Color, want color.RGBA) {
	t.Helper()
	r, g, b, a := got.RGBA()
	actual := color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
	if actual != want {
		t.Fatalf("color = %#v, want %#v", actual, want)
	}
}

func TestAnimatedGIFPreviewKeepsOnlyScaledFrames(t *testing.T) {
	palette := color.Palette{color.Black, color.White}
	animation := &gif.GIF{Config: stdimage.Config{Width: 64, Height: 32, ColorModel: palette}}
	for i := 0; i < 3; i++ {
		animation.Image = append(animation.Image, stdimage.NewPaletted(stdimage.Rect(0, 0, 64, 32), palette))
		animation.Delay = append(animation.Delay, 5)
	}
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, animation); err != nil {
		t.Fatal(err)
	}
	decoded, err := decodePreviewFromReader(bytes.NewReader(data.Bytes()), "animated.gif", "animated.gif", 16)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.AnimationFrames != nil || decoded.Image != nil {
		t.Fatal("preview retained full-size frames")
	}
	if len(decoded.AnimationPreviewFrames) != 3 {
		t.Fatalf("preview frames = %d, want 3", len(decoded.AnimationPreviewFrames))
	}
	for i, frame := range decoded.AnimationPreviewFrames {
		if got := frame.Bounds().Size(); got != stdimage.Pt(16, 8) {
			t.Fatalf("frame %d size = %v, want (16,8)", i, got)
		}
	}
}
