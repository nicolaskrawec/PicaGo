package image

import (
	stddraw "image"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
)

// uploadBandBytes is the size of the pixel bands sent to the GPU. Ebitengine
// copies each upload into a buffer that it keeps for reuse (up to 32 buffers
// or 1 GiB). Uploading a photo in small bands keeps those buffers small
// instead of retaining whole 100 MB photos after they are displayed.
const uploadBandBytes = 1 << 20

// newPhotoTexture uploads img to a GPU texture of its own.
//
// Photos are kept off Ebitengine's shared texture atlas. An atlas page stays
// allocated as long as any image on it lives, and pages grow up to
// 16384x16384, so freed photos kept gigabytes of graphics memory.
func newPhotoTexture(img stddraw.Image) *ebiten.Image {
	bounds := img.Bounds()
	rgba, ok := img.(*stddraw.RGBA)
	if !ok || bounds.Empty() || rgba.Stride != 4*bounds.Dx() {
		texture := ebiten.NewImageFromImageWithOptions(img, &ebiten.NewImageFromImageOptions{Unmanaged: true})
		sendPixelsNow(texture)
		return texture
	}
	texture := newPhotoTextureSize(bounds.Dx(), bounds.Dy())
	rows := max(1, uploadBandBytes/rgba.Stride)
	for y := bounds.Min.Y; y < bounds.Max.Y; y += rows {
		end := min(y+rows, bounds.Max.Y)
		start := rgba.PixOffset(bounds.Min.X, y)
		band := rgba.Pix[start : start+(end-y)*rgba.Stride]
		texture.SubImage(stddraw.Rect(0, y-bounds.Min.Y, bounds.Dx(), end-bounds.Min.Y)).(*ebiten.Image).WritePixels(band)
	}
	sendPixelsNow(texture)
	return texture
}

// newPhotoTextureSize returns an empty texture of its own, off the atlas.
func newPhotoTextureSize(width, height int) *ebiten.Image {
	return ebiten.NewImageWithOptions(stddraw.Rect(0, 0, width, height), &ebiten.NewImageOptions{Unmanaged: true})
}

var (
	uploadTargetOnce sync.Once
	uploadTarget     *ebiten.Image
)

// sendPixelsNow makes Ebitengine send the texture's pixels to the GPU at the
// end of this frame. Otherwise it keeps a CPU copy of them until the texture
// is first drawn, which for a prefetched photo can be much later, or never.
// Drawing one pixel of it onto a 1x1 image is enough to trigger the upload.
func sendPixelsNow(texture *ebiten.Image) {
	bounds := texture.Bounds()
	if bounds.Empty() {
		return
	}
	uploadTargetOnce.Do(func() {
		uploadTarget = ebiten.NewImageWithOptions(stddraw.Rect(0, 0, 1, 1), &ebiten.NewImageOptions{Unmanaged: true})
	})
	corner := stddraw.Rect(bounds.Min.X, bounds.Min.Y, bounds.Min.X+1, bounds.Min.Y+1)
	uploadTarget.DrawImage(texture.SubImage(corner).(*ebiten.Image), nil)
}
