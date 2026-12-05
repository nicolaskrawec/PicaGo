package jpegn

import (
	"encoding/binary"
	"runtime"
	"sync"
)

// PicaGo change: fused, parallel YCbCr to RGBA conversion.
//
// The generic path upsamples each chroma plane to full size (two extra
// 24-megapixel planes for a camera photo), then converts the three planes.
// convertYCbCrFused instead expands one chroma row at a time into a small
// buffer that stays in the CPU cache and converts that row immediately with
// the same SIMD kernel, splitting the image into bands converted in
// parallel. The result is identical to nearest-neighbour upsampling.

// fusedConvertDisabled forces the generic path, for tests.
var fusedConvertDisabled bool

// minRowsPerWorker keeps small images on a single goroutine.
const minRowsPerWorker = 64

// convertYCbCrFused converts d.comp[0..2] to d.pixels when the luma plane is
// full size and the chroma planes only need nearest-neighbour upsampling by
// powers of two. It returns false, without writing anything, otherwise.
func (d *decoder) convertYCbCrFused() bool {
	if fusedConvertDisabled || d.ncomp != 3 || d.isRGB || d.upsampleMethod != NearestNeighbor {
		return false
	}
	width, height := d.width, d.height
	if width <= 0 || height <= 0 || len(d.pixels) < width*height*4 {
		return false
	}
	y := &d.comp[0]
	if y.width < width || y.height < height {
		return false
	}
	cb, cr := &d.comp[1], &d.comp[2]
	xShift, yShift, ok := chromaShifts(cb, width, height)
	if !ok {
		return false
	}
	if xs, ys, ok := chromaShifts(cr, width, height); !ok || xs != xShift || ys != yShift {
		return false
	}

	convertRows := func(first, last int) {
		cbRow := make([]byte, width)
		crRow := make([]byte, width)
		for row := first; row < last; row++ {
			src := row >> yShift
			expandChromaRow(cbRow, cb.pixels[src*cb.stride:src*cb.stride+cb.width], xShift)
			expandChromaRow(crRow, cr.pixels[src*cr.stride:src*cr.stride+cr.width], xShift)
			yCbCrToRGBA(
				&component{pixels: y.pixels[row*y.stride : row*y.stride+width], stride: width},
				&component{pixels: cbRow, stride: width},
				&component{pixels: crRow, stride: width},
				d.pixels[row*width*4:(row+1)*width*4], width, 1)
		}
	}
	parallelRows(height, convertRows)

	return true
}

// chromaShifts returns how many times a chroma plane must be doubled
// horizontally and vertically to cover width x height, as the generic
// nearest-neighbour upsampler does.
func chromaShifts(c *component, width, height int) (xShift, yShift uint, ok bool) {
	if c.width <= 0 || c.height <= 0 || len(c.pixels) == 0 {
		return 0, 0, false
	}
	for w := c.width; w < width; w <<= 1 {
		xShift++
	}
	for h := c.height; h < height; h <<= 1 {
		yShift++
	}
	if xShift > 2 || yShift > 2 {
		return 0, 0, false
	}
	// Every output row must map to a stored chroma row.
	if (height-1)>>yShift >= c.height || len(c.pixels) < ((height-1)>>yShift)*c.stride+c.width {
		return 0, 0, false
	}
	return xShift, yShift, true
}

// expandChromaRow fills dst with src, each sample repeated 1<<xShift times.
func expandChromaRow(dst, src []byte, xShift uint) {
	switch xShift {
	case 0:
		copy(dst, src)
	case 1:
		n := min(len(src), len(dst)/2)
		x := 0
		for ; x+4 <= n; x += 4 {
			s := uint64(binary.LittleEndian.Uint32(src[x:]))
			// Spread 4 bytes abcd to aabbccdd.
			s = (s | s<<16) & 0x0000FFFF0000FFFF
			s = (s | s<<8) & 0x00FF00FF00FF00FF
			binary.LittleEndian.PutUint64(dst[2*x:], s|s<<8)
		}
		for ; x < n; x++ {
			dst[2*x] = src[x]
			dst[2*x+1] = src[x]
		}
		// An odd width needs one more sample than the doubled row holds.
		for i := 2 * n; i < len(dst); i++ {
			dst[i] = src[min(i>>1, len(src)-1)]
		}
	default:
		for i := range dst {
			dst[i] = src[min(i>>xShift, len(src)-1)]
		}
	}
}

// parallelRows calls work on bands of rows [first, last) covering [0, height),
// on up to GOMAXPROCS goroutines.
func parallelRows(height int, work func(first, last int)) {
	workers := min(runtime.GOMAXPROCS(0), height/minRowsPerWorker)
	if workers <= 1 {
		work(0, height)

		return
	}
	band := (height + workers - 1) / workers
	var wg sync.WaitGroup
	for first := 0; first < height; first += band {
		last := min(first+band, height)
		wg.Add(1)
		go func() {
			defer wg.Done()
			work(first, last)
		}()
	}
	wg.Wait()
}
