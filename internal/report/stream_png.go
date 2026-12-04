package report

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
)

const (
	// renderBandHeight bounds peak pixel buffer memory during PNG rendering.
	// Even a 2720x256 (2x HiDPI) RGBA scratch band uses ~2.7 MiB regardless of height.
	renderBandHeight = 256
	// maxRenderHeight allows thousands of nodes in a single image while guarding
	// against pathological inputs. When 2x HiDPI exceeds this bound, the renderer
	// gracefully falls back to 1x before failing.
	maxRenderHeight = 200000
	// maxRenderWidth bounds horizontal band allocation at 2x HiDPI.
	maxRenderWidth = 8192
	idatChunkSize  = 32 << 10
)

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

type idatChunkWriter struct {
	dst *bytes.Buffer
	buf []byte
}

func (w *idatChunkWriter) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		room := idatChunkSize - len(w.buf)
		if len(p) < room {
			w.buf = append(w.buf, p...)
			break
		}
		w.buf = append(w.buf, p[:room]...)
		p = p[room:]
		w.flush()
	}
	return total, nil
}

func (w *idatChunkWriter) flush() {
	if len(w.buf) == 0 {
		return
	}
	writePNGChunk(w.dst, "IDAT", w.buf)
	w.buf = w.buf[:0]
}

func writePNGChunk(dst *bytes.Buffer, kind string, payload []byte) {
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	dst.Write(lenBuf[:])
	dst.WriteString(kind)
	dst.Write(payload)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte(kind))
	_, _ = crc.Write(payload)
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
	dst.Write(crcBuf[:])
}

// encodeBandedPNG renders an opaque width x height image in horizontal strips
// cleared to bg and streams 24-bit RGB PNG scanlines directly into zlib, keeping
// pixel RAM independent of height even for very tall reports with thousands of nodes.
func encodeBandedPNG(width, height int, bg color.RGBA, drawBand func(band *image.RGBA)) ([]byte, error) {
	var out bytes.Buffer
	out.Grow(64 << 10)
	out.Write(pngSignature)

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // truecolor RGB (opaque)
	writePNGChunk(&out, "IHDR", ihdr[:])

	idat := &idatChunkWriter{dst: &out, buf: make([]byte, 0, idatChunkSize)}
	zw, err := zlib.NewWriterLevel(idat, zlib.DefaultCompression)
	if err != nil {
		return nil, err
	}

	bandH := min(height, renderBandHeight)
	scratch := image.NewRGBA(image.Rect(0, 0, width, bandH))
	rowBytes := width * 3
	curRGB := make([]byte, rowBytes)
	prevRGB := make([]byte, rowBytes)
	subRow := make([]byte, 1+rowBytes)
	upRow := make([]byte, 1+rowBytes)
	subRow[0] = 1 // PNG Sub filter
	upRow[0] = 2  // PNG Up filter

	for y0 := 0; y0 < height; y0 += renderBandHeight {
		y1 := min(height, y0+renderBandHeight)
		h := y1 - y0
		band := &image.RGBA{
			Pix:    scratch.Pix[:h*scratch.Stride],
			Stride: scratch.Stride,
			Rect:   image.Rect(0, y0, width, y1),
		}
		draw.Draw(band, band.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
		drawBand(band)

		for row := 0; row < h; row++ {
			src := band.Pix[row*band.Stride : row*band.Stride+width*4]
			for x := 0; x < width; x++ {
				curRGB[x*3] = src[x*4]
				curRGB[x*3+1] = src[x*4+1]
				curRGB[x*3+2] = src[x*4+2]
			}
			// Pick the better of Sub (1) vs Up (2) filter per scanline using
			// standard minimum-sum-of-abs-signed-residuals heuristic.
			var subScore, upScore int
			for i := 0; i < rowBytes; i++ {
				var left byte
				if i >= 3 {
					left = curRGB[i-3]
				}
				dSub := curRGB[i] - left
				subRow[1+i] = dSub
				if dSub < 128 {
					subScore += int(dSub)
				} else {
					subScore += 256 - int(dSub)
				}

				dUp := curRGB[i] - prevRGB[i]
				upRow[1+i] = dUp
				if dUp < 128 {
					upScore += int(dUp)
				} else {
					upScore += 256 - int(dUp)
				}
			}
			chosen := subRow
			if upScore < subScore {
				chosen = upRow
			}
			if _, err := zw.Write(chosen); err != nil {
				return nil, err
			}
			curRGB, prevRGB = prevRGB, curRGB
		}
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	idat.flush()
	writePNGChunk(&out, "IEND", nil)
	return out.Bytes(), nil
}
