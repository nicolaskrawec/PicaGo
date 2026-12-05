# Modified copy of jpegn

This is github.com/gen2brain/jpegn v0.6.1 (MIT License, see LICENSE),
used by PicaGo through a `replace` directive in the root go.mod.

Changes from v0.6.1:

- `upsample_noasm.go`: a fast path for 4:2:2 chroma (2x1 upsampling), used by
  many cameras. It previously went through the generic per-pixel loop.
- `decoder.go`: `transform` (EXIF rotation and flipping) moves whole pixels as
  32-bit words and walks 64x64 tiles for 90/270 degree rotations, instead of
  copying 4 bytes per pixel with a switch inside the loop. Bands of rows are
  moved in parallel.
- `convert_fused.go`, called from `convert` in `decoder.go`: for YCbCr images
  whose chroma only needs nearest-neighbour upsampling (4:4:4, 4:2:2, 4:4:0,
  4:2:0), each chroma row is expanded into a small buffer and converted
  straight away with the same SIMD kernel, in parallel bands. The full-size
  chroma planes are no longer allocated. The output is unchanged.
- `jpegn.go`: when the frame header lies past the 16 KB prefix read by
  `DecodeConfig` (camera EXIF data with an embedded thumbnail often takes
  more), `headersUpToFrame` walks the segments and skips metadata payloads
  instead of reading the whole file. `image.DecodeConfig` uses it for every
  JPEG that PicaGo opens.
- `picago_patch_test.go`: checks these changes, the upsampling, rotation and
  fused conversion against the original algorithms.

The upstream tests and test images are not copied. Full-resolution decoding of
24-megapixel Sony photos went from about 245 ms to about 145 ms, and
uses about 40 MB less memory per photo.

To update jpegn: copy the new release here (without testdata and its tests),
reapply these changes, run `go test .` in this folder, then measure with
BenchmarkWorkload in internal/image. Drop this copy and the `replace` once
upstream includes equivalent changes.
