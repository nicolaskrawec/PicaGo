package image

import (
	"bytes"
	"errors"
	stddraw "image"
	stdjpeg "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"github.com/gen2brain/jpegn"
	"github.com/hajimehoshi/ebiten/v2"
	xdraw "golang.org/x/image/draw"
)

const (
	maxImageFileBytes = 100 * 1024 * 1024
	maxImagePixels    = int64(100_000_000)
)

// defaultMaxTextureDimension is the largest texture side used by default. It
// matches Direct3D 11 (feature level 11), Metal on Apple GPUs and current
// OpenGL drivers, minus the one-pixel padding Ebitengine adds to textures.
const defaultMaxTextureDimension = 16384 - 2

var maxTextureDimension atomic.Int64

// MaxTextureDimension returns the longest texture side the viewer will upload.
// Larger images are downscaled to it instead of crashing the GPU allocator.
func MaxTextureDimension() int {
	if value := maxTextureDimension.Load(); value > 0 {
		return int(value)
	}
	return defaultMaxTextureDimension
}

// SetMaxTextureDimension overrides the texture limit, for GPUs limited to
// 8192 pixels. Values <= 0 restore the default.
func SetMaxTextureDimension(dimension int) {
	if dimension <= 0 {
		maxTextureDimension.Store(0)
		return
	}
	maxTextureDimension.Store(int64(max(64, dimension-2)))
}

var (
	ErrFileTooLarge  = errors.New("image file too large")
	ErrTooManyPixels = errors.New("image has too many pixels")
)

type LoadedImage struct {
	FileName        string
	FilePath        string
	DecodeMethod    string
	Width           int
	Height          int
	HasTransparency bool
	EXIF            []EXIFTag
	GPUTexture      *ebiten.Image
	animation       *loadedAnimation
}

type DecodedImage struct {
	FileName        string
	FilePath        string
	DecodeMethod    string
	Width           int
	Height          int
	HasTransparency bool
	EXIF            []EXIFTag
	Image           stddraw.Image
	// Preview is deliberately kept separate from Image: it can be uploaded to
	// the GPU quickly while the full-resolution texture is deferred.
	Preview                stddraw.Image
	AnimationFrames        []stddraw.Image
	AnimationPreviewFrames []stddraw.Image
	AnimationDelays        []time.Duration
	AnimationLoopCount     int
}

// Release drops the CPU-side image references immediately. The memory is
// then reclaimed by Go's garbage collector instead of waiting for the next
// collection cycle while the prefetch cache keeps changing.
func (decoded *DecodedImage) Release() {
	if decoded == nil {
		return
	}
	decoded.Image = nil
	decoded.Preview = nil
	decoded.AnimationFrames = nil
	decoded.AnimationPreviewFrames = nil
	decoded.AnimationDelays = nil
}

func LoadFile(path string) (*LoadedImage, error) {
	decoded, err := DecodeFile(path)
	if err != nil {
		return nil, err
	}
	return NewLoadedImage(decoded), nil
}

// decodeOptions selects how much work a decode performs. A zero value decodes
// the full-resolution image (bounded by the GPU texture limit) with metadata.
type decodeOptions struct {
	// maxDimension > 0 produces a Preview whose longest side does not exceed
	// it. Zero decodes the full image.
	maxDimension int
	// skipEXIF avoids parsing metadata that the caller will discard
	// (thumbnails).
	skipEXIF bool
	// firstFrameOnly decodes only the first frame of animated formats.
	firstFrameOnly bool
	// config holds the header already read during validation, so the JPEG
	// decoder does not parse the headers a second time.
	config *stddraw.Config
	// keepNearFullSize keeps the original pixels instead of a preview when
	// the image is less than twice maxDimension (see nearFullSizeDimension).
	keepNearFullSize bool
	// colorTransformRead says that colorTransform already holds the
	// conversion to sRGB read from the file (nil when none is needed).
	colorTransformRead bool
	colorTransform     *colorTransform
}

// nearFullSizeDimension returns the preview size to decode for an image of
// width x height. JPEG can only shrink cheaply by halves during decoding, so
// a preview of an image smaller than twice the screen costs a full decode
// plus a resize, and a second full decode when the user zooms in. In that
// case the original size is kept: it is cheaper and already final.
func nearFullSizeDimension(width, height, maxDimension int) int {
	longest := max(width, height)
	if maxDimension > 0 && longest > maxDimension && longest < 2*maxDimension && longest <= MaxTextureDimension() {
		return longest
	}
	return maxDimension
}

func osOpener(path string) func() (fs.File, error) {
	return func() (fs.File, error) { return os.Open(path) }
}

func fsOpener(fsys fs.FS, path string) func() (fs.File, error) {
	return func() (fs.File, error) { return fsys.Open(path) }
}

// openValidatedImage opens a file once, validates its size and header, and
// rewinds it for decoding. Only sources that cannot seek are opened again.
func openValidatedImage(open func() (fs.File, error)) (fs.File, stddraw.Config, error) {
	file, err := open()
	if err != nil {
		return nil, stddraw.Config{}, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, stddraw.Config{}, err
	}
	if info.Size() > maxImageFileBytes {
		_ = file.Close()
		return nil, stddraw.Config{}, ErrFileTooLarge
	}
	config, err := validateImageConfig(file)
	if err != nil {
		_ = file.Close()
		return nil, stddraw.Config{}, err
	}
	if seeker, ok := file.(io.Seeker); ok {
		if _, err := seeker.Seek(0, io.SeekStart); err == nil {
			return file, config, nil
		}
	}
	_ = file.Close()
	file, err = open()
	if err != nil {
		return nil, stddraw.Config{}, err
	}
	return file, config, nil
}

func decodeOpened(open func() (fs.File, error), path string, options decodeOptions) (*DecodedImage, error) {
	file, config, err := openValidatedImage(open)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	options.config = &config
	return decodeWithOptions(file, filepath.Base(path), path, options)
}

func DecodeFile(path string) (*DecodedImage, error) {
	return decodeOpened(osOpener(path), path, decodeOptions{})
}

// DecodeFileForDisplay decodes the image to show now. A photo less than
// twice the screen size keeps its full size: a JPEG that large cannot be
// decoded at a reduced scale, and the full size avoids resizing it now and
// decoding it again when the user zooms in.
func DecodeFileForDisplay(path string, maxDimension int) (*DecodedImage, error) {
	return decodePreviewOpened(osOpener(path), path, maxDimension, true)
}

// DecodeFileForPrefetch decodes a neighbouring image at screen size. Its
// texture waits in the prefetch cache, where a full-size 24-megapixel photo
// would take 64-96 MB of graphics memory instead of about 30 MB.
func DecodeFileForPrefetch(path string, maxDimension int) (*DecodedImage, error) {
	return decodePreviewOpened(osOpener(path), path, maxDimension, false)
}

func decodePreviewOpened(open func() (fs.File, error), path string, maxDimension int, keepNearFullSize bool) (*DecodedImage, error) {
	decoded, err := decodeOpened(open, path, decodeOptions{maxDimension: max(1, maxDimension), keepNearFullSize: keepNearFullSize})
	if err != nil {
		return nil, err
	}
	return keepPreviewOnly(decoded), nil
}

// DecodeFileThumbnail decodes a file and retains only a small, display-ready
// image. The full-size decode is released before returning so thumbnail caches
// never keep the original pixels alive.
func DecodeFileThumbnail(path string, maxDimension int) (stddraw.Image, error) {
	return decodeThumbnailOpened(osOpener(path), path, maxDimension)
}

// DecodeFSThumbnail is the fs.FS counterpart of DecodeFileThumbnail. It is
// used for folders received through drag and drop, whose files are not always
// exposed as ordinary operating-system paths.
func DecodeFSThumbnail(fsys fs.FS, path string, maxDimension int) (stddraw.Image, error) {
	return decodeThumbnailOpened(fsOpener(fsys, path), path, maxDimension)
}

func decodeThumbnailOpened(open func() (fs.File, error), path string, maxDimension int) (stddraw.Image, error) {
	maxDimension = max(1, maxDimension)
	file, config, err := openValidatedImage(open)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var transform *colorTransform
	seeker, seekable := file.(io.ReadSeeker)
	if seekable {
		transform = readColorTransform(seeker, path)
	}
	if seekable && isJPEGFile(path) {
		// Most cameras embed a small preview in the EXIF header: reading it
		// avoids decoding (and, on a hard disk, reading) the whole photo.
		// Accept it only when it is nearly as large as the requested size.
		// It is stored in the color space of the photo.
		if thumbnail, ok := embeddedJPEGThumbnail(seeker, config.Width, config.Height, maxDimension*3/4); ok {
			thumbnail = toPackedRGBA(makePreview(thumbnail, maxDimension))
			if transform != nil {
				transform.applyImage(thumbnail)
			}
			return thumbnail, nil
		}
		if _, err := seeker.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
	}
	decoded, err := decodeWithOptions(file, filepath.Base(path), path, decodeOptions{
		maxDimension: maxDimension, skipEXIF: true, firstFrameOnly: true, config: &config,
		colorTransformRead: seekable, colorTransform: transform,
	})
	if err != nil {
		return nil, err
	}
	thumbnail := decoded.Preview
	if thumbnail == nil {
		thumbnail = decoded.Image
	}
	decoded.Release()
	return thumbnail, nil
}

func LoadFS(fsys fs.FS, path string) (*LoadedImage, error) {
	decoded, err := DecodeFS(fsys, path)
	if err != nil {
		return nil, err
	}
	return NewLoadedImage(decoded), nil
}

func DecodeFS(fsys fs.FS, path string) (*DecodedImage, error) {
	return decodeOpened(fsOpener(fsys, path), path, decodeOptions{})
}

func DecodeFSForDisplay(fsys fs.FS, path string, maxDimension int) (*DecodedImage, error) {
	return decodePreviewOpened(fsOpener(fsys, path), path, maxDimension, true)
}

func DecodeFSForPrefetch(fsys fs.FS, path string, maxDimension int) (*DecodedImage, error) {
	return decodePreviewOpened(fsOpener(fsys, path), path, maxDimension, false)
}

func LoadBytes(data []byte, fileName, filePath string) (*LoadedImage, error) {
	decoded, err := DecodeBytes(data, fileName, filePath)
	if err != nil {
		return nil, err
	}
	return NewLoadedImage(decoded), nil
}

func DecodeBytes(data []byte, fileName, filePath string) (*DecodedImage, error) {
	if len(data) > maxImageFileBytes {
		return nil, ErrFileTooLarge
	}
	config, err := validateImageConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return decodeWithOptions(bytes.NewReader(data), fileName, filePath, decodeOptions{config: &config})
}

func validateImageConfig(reader io.Reader) (stddraw.Config, error) {
	config, _, err := stddraw.DecodeConfig(reader)
	if err != nil {
		return config, err
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width) > maxImagePixels/int64(config.Height) {
		return config, ErrTooManyPixels
	}
	return config, nil
}

func decodeFromReader(reader io.Reader, fileName, filePath string, maxDimension int) (*DecodedImage, error) {
	return decodeWithOptions(reader, fileName, filePath, decodeOptions{maxDimension: maxDimension})
}

func decodeWithOptions(reader io.Reader, fileName, filePath string, options decodeOptions) (*DecodedImage, error) {
	// Never produce a texture larger than the GPU accepts. Ebitengine
	// allocates textures lazily and panics outside any recoverable call when
	// a side exceeds the device limit.
	limit := MaxTextureDimension()
	if options.maxDimension > limit {
		options.maxDimension = limit
	}
	if options.keepNearFullSize && options.config != nil {
		options.maxDimension = nearFullSizeDimension(options.config.Width, options.config.Height, options.maxDimension)
	}
	var exif []EXIFTag
	transform := options.colorTransform
	if seeker, ok := reader.(io.ReadSeeker); ok {
		if !options.skipEXIF {
			exif = readEXIF(seeker, fileName)
		}
		if !options.colorTransformRead {
			transform = readColorTransform(seeker, fileName)
		}
	}
	decoded, err := decodeFormat(reader, fileName, filePath, options, exif)
	if decoded != nil && transform != nil {
		transform.applyToDecoded(decoded, options.maxDimension)
	}
	return decoded, err
}

// decodeFormat decodes the pixels with the decoder suited to the file type.
func decodeFormat(reader io.Reader, fileName, filePath string, options decodeOptions, exif []EXIFTag) (*DecodedImage, error) {
	if isJPEGFile(fileName) {
		decoded, err := decodeJPEG(reader, fileName, filePath, options, exif)
		if decoded != nil {
			decoded.EXIF = exif
			finishDecodedImage(decoded, options.maxDimension)
		}
		return decoded, err
	}
	if strings.EqualFold(filepath.Ext(fileName), ".gif") {
		decoded, err := decodeGIF(reader, fileName, filePath, options, exif)
		if decoded != nil {
			finishDecodedImage(decoded, options.maxDimension)
		}
		return decoded, err
	}

	decoded, _, err := stddraw.Decode(reader)
	if err != nil {
		return nil, err
	}

	bounds := decoded.Bounds()
	result := &DecodedImage{
		FileName:        fileName,
		FilePath:        filePath,
		DecodeMethod:    "image.Decode",
		Width:           bounds.Dx(),
		Height:          bounds.Dy(),
		HasTransparency: imageMayHaveAlpha(decoded),
		EXIF:            exif,
		Image:           decoded,
	}
	if options.maxDimension > 0 {
		result.Preview = makePreview(decoded, options.maxDimension)
	}
	finishDecodedImage(result, options.maxDimension)
	return result, nil
}

// finishDecodedImage prepares pixels for a direct GPU upload while still on
// the decoding goroutine: it bounds the full image to the texture limit,
// converts it to tightly packed RGBA (Ebitengine otherwise converts it on the
// main thread during upload) and settles whether the image is transparent.
func finishDecodedImage(decoded *DecodedImage, maxDimension int) {
	if decoded == nil {
		return
	}
	limit := MaxTextureDimension()
	if maxDimension <= 0 && decoded.Image != nil {
		decoded.Image = toPackedRGBA(makePreview(decoded.Image, limit))
		for i, frame := range decoded.AnimationFrames {
			decoded.AnimationFrames[i] = toPackedRGBA(makePreview(frame, limit))
		}
		if len(decoded.AnimationFrames) > 0 {
			decoded.Image = decoded.AnimationFrames[0]
		}
	}
	if decoded.Preview != nil {
		decoded.Preview = toPackedRGBA(decoded.Preview)
	}
	if decoded.HasTransparency && len(decoded.AnimationFrames) <= 1 {
		// Scan the smallest available copy. The decoder type only says that an
		// alpha channel exists; many such images are fully opaque and should
		// keep their shadow.
		sample := decoded.Preview
		if sample == nil {
			sample = decoded.Image
		}
		decoded.HasTransparency = hasTransparentPixels(sample)
	}
}

func isJPEGFile(fileName string) bool {
	ext := strings.ToLower(filepath.Ext(fileName))
	return ext == ".jpg" || ext == ".jpeg"
}

// decodeJPEG uses JPEG's native IDCT scaling for display-sized images. This
// avoids allocating a full-resolution pixel buffer before resizing it. jpegn
// is pure Go (and uses SIMD where available); the standard decoder remains a
// compatibility fallback for JPEG variants it does not support.
func decodeJPEG(reader io.Reader, fileName, filePath string, options decodeOptions, exif []EXIFTag) (*DecodedImage, error) {
	maxDimension := options.maxDimension
	// RGBA output lets the decoder convert colours with its SIMD paths here,
	// instead of Ebitengine converting YCbCr on the main thread at upload.
	decodeOptions := &jpegn.Options{AutoRotate: true, ToRGBA: true}

	// A full-resolution load does not need a preliminary header pass. Decode
	// the source once and obtain dimensions from the resulting image.
	if maxDimension <= 0 {
		decoded, err := jpegn.Decode(withKnownLength(reader), decodeOptions)
		decodeMethod := "jpegn"
		if err != nil {
			// Retry only when the source can be rewound; this preserves the
			// compatibility fallback without buffering the compressed file.
			if seeker, ok := reader.(io.Seeker); ok {
				if _, seekErr := seeker.Seek(0, io.SeekStart); seekErr == nil {
					decoded, err = stdjpeg.Decode(reader)
					decodeMethod = "image/jpeg"
				}
			}
			if err != nil {
				return nil, err
			}
		}
		result := decodedImageResult(decoded, fileName, filePath)
		result.DecodeMethod = decodeMethod
		return result, nil
	}

	// Read only the headers before decoding. Buffer non-seekable sources once;
	// local files and byte readers can be rewound without copying the JPEG.
	seeker, ok := reader.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(reader)
		if err != nil {
			return nil, err
		}
		seeker = bytes.NewReader(data)
	}

	width, height := 0, 0
	if options.config != nil {
		width, height = options.config.Width, options.config.Height
	} else {
		config, err := jpegn.DecodeConfig(seeker)
		if err != nil {
			return nil, err
		}
		if _, err := seeker.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		width, height = config.Width, config.Height
	}
	orientation, known := orientationFromEXIF(exif)
	if !known {
		orientation = jpegEXIFOrientation(seeker)
		if _, err := seeker.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
	}
	if options.keepNearFullSize {
		maxDimension = nearFullSizeDimension(width, height, maxDimension)
	}
	denom := jpegScaleDenom(max(width, height), maxDimension)
	if denom > 1 {
		decodeOptions.ScaleDenom = denom
	}

	decoded, err := jpegn.Decode(withKnownLength(seeker), decodeOptions)
	decodeMethod := "jpegn"
	if err != nil {
		// Keep compatibility with the standard library for uncommon JPEG
		// variants rejected by jpegn (for example arithmetic-coded files).
		if _, seekErr := seeker.Seek(0, io.SeekStart); seekErr != nil {
			return nil, seekErr
		}
		decoded, err = stdjpeg.Decode(seeker)
		decodeMethod = "image/jpeg"
		if err != nil {
			return nil, err
		}
	}

	metadataWidth, metadataHeight := orientedJPEGDimensions(width, height, orientation)
	result := &DecodedImage{
		FileName: fileName, FilePath: filePath,
		DecodeMethod: decodeMethod,
		// AutoRotate can swap the dimensions for EXIF orientations 5-8.
		Width: metadataWidth, Height: metadataHeight,
		HasTransparency: false, Image: decoded,
	}
	result.Preview = makePreview(decoded, maxDimension)
	return result, nil
}

// knownLengthReader reports how many bytes are left to read. jpegn then
// reads the file into one buffer of the right size; with a plain file it
// would grow a buffer with io.ReadAll, copying the photo several times.
type knownLengthReader struct {
	io.Reader
	remaining int
}

func (r *knownLengthReader) Len() int { return r.remaining }

func (r *knownLengthReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.remaining -= n
	return n, err
}

// withKnownLength wraps an open file so that its remaining size is known.
func withKnownLength(reader io.Reader) io.Reader {
	if _, ok := reader.(interface{ Len() int }); ok {
		return reader
	}
	file, ok := reader.(interface {
		io.ReadSeeker
		Stat() (fs.FileInfo, error)
	})
	if !ok {
		return reader
	}
	info, err := file.Stat()
	if err != nil {
		return reader
	}
	offset, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return reader
	}
	remaining := info.Size() - offset
	if remaining <= 0 || remaining > maxImageFileBytes {
		return reader
	}
	return &knownLengthReader{Reader: file, remaining: int(remaining)}
}

// orientationFromEXIF reuses the tags already read for the info overlay, so
// the JPEG metadata is not parsed a second time just for the orientation.
func orientationFromEXIF(tags []EXIFTag) (int, bool) {
	if tags == nil {
		return 1, false
	}
	for _, tag := range tags {
		if tag.Name != "Orientation" {
			continue
		}
		value, err := strconv.Atoi(strings.TrimSpace(tag.Value))
		if err != nil || value < 1 || value > 8 {
			return 1, false
		}
		return value, true
	}
	// The metadata was readable and contains no orientation tag.
	return 1, true
}

func jpegEXIFOrientation(reader io.Reader) int {
	exif, err := jpegn.DecodeExif(reader)
	if err != nil || exif.Orientation < 1 || exif.Orientation > 8 {
		return 1
	}
	return exif.Orientation
}

func orientedJPEGDimensions(width, height, orientation int) (int, int) {
	if orientation >= 5 && orientation <= 8 {
		return height, width
	}
	return width, height
}

func decodedImageResult(decoded stddraw.Image, fileName, filePath string) *DecodedImage {
	bounds := decoded.Bounds()
	return &DecodedImage{
		FileName: fileName, FilePath: filePath,
		Width: bounds.Dx(), Height: bounds.Dy(),
		HasTransparency: false, Image: decoded,
	}
}

func jpegScaleDenom(longest, maxDimension int) int {
	denom := 1
	for _, candidate := range []int{2, 4, 8} {
		if longest/candidate >= maxDimension {
			denom = candidate
		}
	}
	return denom
}

// decodePreviewFromReader keeps only the screen-sized result. Decoding most
// formats still requires a temporary full-resolution image, but that buffer is
// no longer retained by navigation caches or while a preview is displayed.
func decodePreviewFromReader(reader io.Reader, fileName, filePath string, maxDimension int) (*DecodedImage, error) {
	decoded, err := decodeWithOptions(reader, fileName, filePath, decodeOptions{maxDimension: max(1, maxDimension), keepNearFullSize: true})
	if err != nil {
		return nil, err
	}
	return keepPreviewOnly(decoded), nil
}

func keepPreviewOnly(decoded *DecodedImage) *DecodedImage {
	if decoded.Preview == nil {
		decoded.Preview = decoded.Image
	}
	decoded.Image = nil
	decoded.AnimationFrames = nil
	return decoded
}

func makePreview(source stddraw.Image, maxDimension int) stddraw.Image {
	bounds := source.Bounds()
	longest := bounds.Dx()
	if bounds.Dy() > longest {
		longest = bounds.Dy()
	}
	if longest <= maxDimension {
		return source
	}
	scale := float64(maxDimension) / float64(longest)
	width := max(1, int(float64(bounds.Dx())*scale))
	height := max(1, int(float64(bounds.Dy())*scale))
	preview := stddraw.NewRGBA(stddraw.Rect(0, 0, width, height))
	xdraw.ApproxBiLinear.Scale(preview, preview.Bounds(), source, bounds, xdraw.Src, nil)
	return preview
}

// toPackedRGBA returns img as an *image.RGBA whose Pix can be uploaded to the
// GPU without another conversion. The conversion, when needed, runs on the
// caller's goroutine rather than inside Ebitengine on the main thread.
func toPackedRGBA(img stddraw.Image) stddraw.Image {
	if img == nil {
		return nil
	}
	bounds := img.Bounds()
	if rgba, ok := img.(*stddraw.RGBA); ok && bounds.Min == (stddraw.Point{}) && rgba.Stride == 4*bounds.Dx() {
		return rgba
	}
	if paletted, ok := img.(*stddraw.Paletted); ok && bounds.Min == (stddraw.Point{}) {
		// Ebitengine converts paletted images efficiently itself.
		return paletted
	}
	rgba := stddraw.NewRGBA(stddraw.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	xdraw.Draw(rgba, rgba.Bounds(), img, bounds.Min, xdraw.Src)
	return rgba
}

// imageMayHaveAlpha reports whether the decoded pixel type can carry
// transparency at all. Opaque types never need a pixel scan.
func imageMayHaveAlpha(img stddraw.Image) bool {
	switch typed := img.(type) {
	case *stddraw.YCbCr, *stddraw.Gray, *stddraw.Gray16, *stddraw.CMYK:
		return false
	case *stddraw.Paletted:
		for _, entry := range typed.Palette {
			if _, _, _, alpha := entry.RGBA(); alpha != 0xffff {
				return true
			}
		}
		return false
	default:
		return true
	}
}

// hasTransparentPixels scans for any non-opaque pixel and stops at the first.
func hasTransparentPixels(img stddraw.Image) bool {
	switch typed := img.(type) {
	case nil:
		return false
	case *stddraw.RGBA:
		return anyAlphaBelowOpaque(typed.Pix, typed.Stride, typed.Rect.Dx(), typed.Rect.Dy())
	case *stddraw.NRGBA:
		return anyAlphaBelowOpaque(typed.Pix, typed.Stride, typed.Rect.Dx(), typed.Rect.Dy())
	}
	if !imageMayHaveAlpha(img) {
		return false
	}
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if _, _, _, alpha := img.At(x, y).RGBA(); alpha != 0xffff {
				return true
			}
		}
	}
	return false
}

func anyAlphaBelowOpaque(pix []byte, stride, width, height int) bool {
	for y := 0; y < height; y++ {
		row := pix[y*stride : y*stride+4*width]
		for i := 3; i < len(row); i += 4 {
			if row[i] != 0xff {
				return true
			}
		}
	}
	return false
}

func NewLoadedImage(decoded *DecodedImage) *LoadedImage {
	if decoded == nil {
		return nil
	}

	loaded := &LoadedImage{
		FileName:        decoded.FileName,
		FilePath:        decoded.FilePath,
		DecodeMethod:    decoded.DecodeMethod,
		Width:           decoded.Width,
		Height:          decoded.Height,
		HasTransparency: decoded.HasTransparency,
		EXIF:            decoded.EXIF,
		GPUTexture:      newPhotoTexture(decoded.Image),
	}
	loaded.installAnimation(decoded.AnimationFrames, decoded.AnimationDelays, decoded.AnimationLoopCount)
	return loaded
}

func NewLoadedPreviewImage(decoded *DecodedImage) *LoadedImage {
	if decoded == nil {
		return nil
	}
	textureSource := decoded.Preview
	if textureSource == nil {
		textureSource = decoded.Image
	}
	loaded := &LoadedImage{
		FileName: decoded.FileName, FilePath: decoded.FilePath,
		DecodeMethod: decoded.DecodeMethod,
		Width:        decoded.Width, Height: decoded.Height,
		HasTransparency: decoded.HasTransparency,
		EXIF:            decoded.EXIF,
	}
	frames := decoded.AnimationPreviewFrames
	if len(frames) == 0 {
		frames = decoded.AnimationFrames
	}
	if len(frames) > 1 && len(frames) == len(decoded.AnimationDelays) {
		// The first animation frame is the preview: upload it only once.
		loaded.installAnimation(frames, decoded.AnimationDelays, decoded.AnimationLoopCount)
		return loaded
	}
	loaded.GPUTexture = newPhotoTexture(textureSource)
	return loaded
}

func (loaded *LoadedImage) Release() {
	if loaded == nil {
		return
	}
	loaded.releaseAnimation()
	if loaded.GPUTexture != nil {
		loaded.GPUTexture.Deallocate()
	}
	loaded.GPUTexture = nil
}

// IsFullResolution reports whether the texture already holds the best
// resolution that can be uploaded: the original size, or the GPU texture
// limit for larger images.
func (loaded *LoadedImage) IsFullResolution() bool {
	if loaded == nil || loaded.GPUTexture == nil {
		return false
	}
	bounds := loaded.GPUTexture.Bounds()
	if bounds.Dx() == loaded.Width && bounds.Dy() == loaded.Height {
		return true
	}
	return max(bounds.Dx(), bounds.Dy()) >= MaxTextureDimension()
}

// TextureLongestSide returns the longest side of the current texture, in
// texture pixels.
func (loaded *LoadedImage) TextureLongestSide() int {
	if loaded == nil || loaded.GPUTexture == nil {
		return 0
	}
	bounds := loaded.GPUTexture.Bounds()
	return max(bounds.Dx(), bounds.Dy())
}

func UpgradeLoadedImage(loaded *LoadedImage, decoded *DecodedImage) {
	if loaded == nil || decoded == nil || decoded.Image == nil {
		return
	}
	// Keep an animation running from where it is instead of restarting it
	// when the sharper frames arrive.
	var startedAt time.Time
	if loaded.animation != nil {
		startedAt = loaded.animation.startedAt
	}
	loaded.releaseAnimation()
	if loaded.GPUTexture != nil {
		loaded.GPUTexture.Deallocate()
	}
	if len(decoded.AnimationFrames) > 1 {
		loaded.installAnimation(decoded.AnimationFrames, decoded.AnimationDelays, decoded.AnimationLoopCount)
		if loaded.animation != nil && !startedAt.IsZero() {
			loaded.animation.startedAt = startedAt
			loaded.UpdateAnimation(time.Now())
		}
		return
	}
	loaded.GPUTexture = newPhotoTexture(decoded.Image)
}

// NewLoadedPreviewCopy creates a GPU-only, screen-sized copy of an already
// loaded texture. It is used when the current full-resolution image becomes a
// navigation neighbour, avoiding a second CPU decode just to keep the previous
// image immediately available.
func NewLoadedPreviewCopy(source *LoadedImage, maxDimension int) *LoadedImage {
	if source == nil || source.GPUTexture == nil || maxDimension <= 0 {
		return nil
	}
	bounds := source.GPUTexture.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	longest := max(width, height)
	if longest <= 0 {
		return nil
	}
	scale := min(1, float64(maxDimension)/float64(longest))
	previewWidth := max(1, int(float64(width)*scale))
	previewHeight := max(1, int(float64(height)*scale))
	texture := newPhotoTextureSize(previewWidth, previewHeight)
	options := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
	options.GeoM.Scale(float64(previewWidth)/float64(width), float64(previewHeight)/float64(height))
	texture.DrawImage(source.GPUTexture, options)
	return &LoadedImage{
		FileName:        source.FileName,
		FilePath:        source.FilePath,
		DecodeMethod:    source.DecodeMethod,
		Width:           source.Width,
		Height:          source.Height,
		HasTransparency: source.HasTransparency,
		EXIF:            source.EXIF,
		GPUTexture:      texture,
	}
}
