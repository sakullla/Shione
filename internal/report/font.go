package report

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"github.com/tideecho/tideecho/internal/regionflags"
	"image"
	"image/color"
	"math"
	"sort"
	"sync"
)

// embeddedFont is the open-source Noto Sans SC variable font. It is a binary
// package asset, not a Go module dependency, so reports render Chinese text
// offline with no font service or new module.
//
//go:embed assets/NotoSansSC-VF.ttf
var embeddedFont []byte

// fontTable is one sfnt table directory entry.
type fontTable struct {
	off    uint32
	length uint32
}

// cmap4Segment is one format 4 mapping segment.
type cmap4Segment struct {
	start, end  uint16
	delta       int16
	rangeOffset uint16
	rangePos    uint32
}

// cmap12Group is one format 12 mapping group.
type cmap12Group struct {
	start, end uint32
	glyph      uint32
}

// fontFace is a deliberately small TrueType reader. It supports the subset of
// sfnt needed to rasterize left-to-right glyphs: cmap format 4 and 12, glyf
// outline contours, hmtx advances and hhea vertical metrics. Noto Sans SC uses
// only simple (non-composite) glyph outlines, so composite glyphs render empty.
type fontFace struct {
	data       []byte
	tables     map[string]fontTable
	unitsPerEm float64
	numGlyphs  int
	ascent     float64
	descent    float64

	loca       []uint32
	advances   []uint16
	glyphOff   uint32
	glyphLen   uint32
	format     int
	segments   []cmap4Segment
	groups     []cmap12Group
	rangeStart uint32

	cache sync.Map // map[glyphKey]*glyphMask
}

type glyphKey struct {
	gid  uint16
	size int
}

func be16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

func parseFont(data []byte) (*fontFace, error) {
	if len(data) < 12 {
		return nil, fmt.Errorf("report: font data is truncated")
	}
	if string(data[:4]) != "\x00\x01\x00\x00" {
		return nil, fmt.Errorf("report: unsupported font format")
	}
	numTables := int(be16(data[4:6]))
	if len(data) < 12+numTables*16 {
		return nil, fmt.Errorf("report: font table directory is truncated")
	}
	f := &fontFace{data: data, tables: make(map[string]fontTable, numTables)}
	for i := 0; i < numTables; i++ {
		base := 12 + i*16
		tag := string(data[base : base+4])
		off := be32(data[base+8:])
		length := be32(data[base+12:])
		if uint64(off)+uint64(length) > uint64(len(data)) {
			return nil, fmt.Errorf("report: font table %q is out of bounds", tag)
		}
		f.tables[tag] = fontTable{off: off, length: length}
	}
	head, ok := f.tables["head"]
	if !ok || head.length < 54 {
		return nil, fmt.Errorf("report: font head table is missing")
	}
	hhea, ok := f.tables["hhea"]
	if !ok || hhea.length < 36 {
		return nil, fmt.Errorf("report: font hhea table is missing")
	}
	maxp, ok := f.tables["maxp"]
	if !ok || maxp.length < 6 {
		return nil, fmt.Errorf("report: font maxp table is missing")
	}
	hmtx, ok := f.tables["hmtx"]
	if !ok {
		return nil, fmt.Errorf("report: font hmtx table is missing")
	}
	loca, ok := f.tables["loca"]
	if !ok {
		return nil, fmt.Errorf("report: font loca table is missing")
	}
	glyf, ok := f.tables["glyf"]
	if !ok {
		return nil, fmt.Errorf("report: font glyf table is missing")
	}
	cmap, ok := f.tables["cmap"]
	if !ok {
		return nil, fmt.Errorf("report: font cmap table is missing")
	}

	f.unitsPerEm = float64(be16(data[head.off+18:]))
	if f.unitsPerEm <= 0 {
		return nil, fmt.Errorf("report: font has an invalid unitsPerEm")
	}
	f.numGlyphs = int(be16(data[maxp.off+4:]))
	f.ascent = float64(int16(be16(data[hhea.off+4:])))
	f.descent = float64(int16(be16(data[hhea.off+6:])))
	numberOfHMetrics := int(be16(data[hhea.off+34:]))
	if numberOfHMetrics <= 0 || numberOfHMetrics > f.numGlyphs {
		return nil, fmt.Errorf("report: font has an invalid hhea numberOfHMetrics")
	}
	if hmtx.length < uint32(numberOfHMetrics)*4 {
		return nil, fmt.Errorf("report: font hmtx table is truncated")
	}
	f.advances = make([]uint16, f.numGlyphs)
	for i := 0; i < f.numGlyphs; i++ {
		index := i
		if index >= numberOfHMetrics {
			index = numberOfHMetrics - 1
		}
		f.advances[i] = be16(data[hmtx.off+uint32(index)*4:])
	}

	indexToLoc := int16(be16(data[head.off+50:]))
	switch indexToLoc {
	case 0:
		if loca.length < uint32(f.numGlyphs+1)*2 {
			return nil, fmt.Errorf("report: font loca table is truncated")
		}
		f.loca = make([]uint32, f.numGlyphs+1)
		for i := range f.loca {
			f.loca[i] = uint32(be16(data[loca.off+uint32(i)*2:])) * 2
		}
	case 1:
		if loca.length < uint32(f.numGlyphs+1)*4 {
			return nil, fmt.Errorf("report: font loca table is truncated")
		}
		f.loca = make([]uint32, f.numGlyphs+1)
		for i := range f.loca {
			f.loca[i] = be32(data[loca.off+uint32(i)*4:])
		}
	default:
		return nil, fmt.Errorf("report: font has an invalid indexToLocFormat")
	}
	for i := 1; i < len(f.loca); i++ {
		if f.loca[i] < f.loca[i-1] {
			return nil, fmt.Errorf("report: font loca offsets are not monotonic")
		}
	}
	if f.loca[len(f.loca)-1] > glyf.length {
		return nil, fmt.Errorf("report: font glyph offsets exceed the glyf table")
	}
	f.glyphOff = glyf.off
	f.glyphLen = glyf.length

	if err := f.parseCmap(cmap); err != nil {
		return nil, err
	}
	return f, nil
}

// parseCmap selects the most capable Unicode subtable: format 12 (full
// repertoire) is preferred over format 4 (BMP only).
func (f *fontFace) parseCmap(cmap fontTable) error {
	if cmap.length < 4 {
		return fmt.Errorf("report: font cmap table is truncated")
	}
	num := int(be16(f.data[cmap.off+2:]))
	if cmap.length < uint32(4+num*8) {
		return fmt.Errorf("report: font cmap encoding records are truncated")
	}
	bestScore := -1
	var bestOff uint32
	var bestFormat int
	for i := 0; i < num; i++ {
		base := cmap.off + 4 + uint32(i)*8
		platform := be16(f.data[base:])
		encoding := be16(f.data[base+2:])
		sub := be32(f.data[base+4:])
		if sub+2 > cmap.length {
			continue
		}
		format := int(be16(f.data[cmap.off+sub:]))
		score := -1
		switch {
		case platform == 3 && encoding == 10 && format == 12:
			score = 40
		case platform == 0 && (encoding == 4 || encoding == 6) && format == 12:
			score = 35
		case platform == 3 && encoding == 1 && format == 4:
			score = 30
		case platform == 0 && (encoding == 3 || encoding == 4) && format == 4:
			score = 25
		case format == 12:
			score = 20
		case format == 4:
			score = 10
		}
		if score > bestScore {
			bestScore = score
			bestOff = sub
			bestFormat = format
		}
	}
	if bestScore < 0 {
		return fmt.Errorf("report: font has no supported Unicode cmap subtable")
	}
	f.format = bestFormat
	switch bestFormat {
	case 12:
		base := cmap.off + bestOff
		if bestOff+16 > cmap.length {
			return fmt.Errorf("report: font cmap format 12 header is truncated")
		}
		count := be32(f.data[base+12:])
		if uint64(bestOff)+16+uint64(count)*12 > uint64(cmap.length) {
			return fmt.Errorf("report: font cmap format 12 groups are truncated")
		}
		f.groups = make([]cmap12Group, count)
		for i := uint32(0); i < count; i++ {
			at := base + 16 + i*12
			f.groups[i] = cmap12Group{
				start: be32(f.data[at:]), end: be32(f.data[at+4:]), glyph: be32(f.data[at+8:]),
			}
		}
	case 4:
		base := cmap.off + bestOff
		if bestOff+14 > cmap.length {
			return fmt.Errorf("report: font cmap format 4 header is truncated")
		}
		segX2 := int(be16(f.data[base+6:]))
		segCount := segX2 / 2
		if segCount == 0 {
			return fmt.Errorf("report: font cmap format 4 has no segments")
		}
		need := uint64(16) + uint64(segX2)*4
		if uint64(bestOff)+need > uint64(cmap.length) {
			return fmt.Errorf("report: font cmap format 4 arrays are truncated")
		}
		endCode := base + 14
		startCode := endCode + uint32(segX2) + 2
		delta := startCode + uint32(segX2)
		rangeOffset := delta + uint32(segX2)
		f.rangeStart = rangeOffset + uint32(segX2)
		f.segments = make([]cmap4Segment, segCount)
		for i := 0; i < segCount; i++ {
			f.segments[i] = cmap4Segment{
				start:       be16(f.data[startCode+uint32(i)*2:]),
				end:         be16(f.data[endCode+uint32(i)*2:]),
				delta:       int16(be16(f.data[delta+uint32(i)*2:])),
				rangeOffset: be16(f.data[rangeOffset+uint32(i)*2:]),
				rangePos:    rangeOffset + uint32(i)*2,
			}
		}
	}
	return nil
}

// glyphIndex maps a rune to a glyph id, returning 0 when unmapped.
func (f *fontFace) glyphIndex(r rune) uint16 {
	cp := uint32(r)
	switch f.format {
	case 12:
		lo, hi := 0, len(f.groups)-1
		for lo <= hi {
			mid := (lo + hi) / 2
			g := f.groups[mid]
			switch {
			case cp < g.start:
				hi = mid - 1
			case cp > g.end:
				lo = mid + 1
			default:
				return uint16(g.glyph + (cp - g.start))
			}
		}
	case 4:
		if cp > 0xffff {
			return 0
		}
		c := uint16(cp)
		lo, hi := 0, len(f.segments)-1
		for lo <= hi {
			mid := (lo + hi) / 2
			seg := f.segments[mid]
			switch {
			case c < seg.start:
				hi = mid - 1
			case c > seg.end:
				lo = mid + 1
			default:
				if seg.rangeOffset == 0 {
					return uint16(int32(c)+int32(seg.delta)) & 0xffff
				}
				at := seg.rangePos + uint32(seg.rangeOffset) + uint32(c-seg.start)*2
				if at+2 > uint32(len(f.data)) {
					return 0
				}
				g := be16(f.data[at:])
				if g == 0 {
					return 0
				}
				return uint16(int32(g)+int32(seg.delta)) & 0xffff
			}
		}
	}
	return 0
}

type rawPoint struct {
	x, y float64
	on   bool
}

type pixelPoint struct {
	x, y float64
}

// glyphContours returns the outline contours of one glyph in font units. The
// second result reports whether the glyph contains an unsupported composite.
func (f *fontFace) glyphContours(gid uint16) ([][]rawPoint, error) {
	if int(gid)+1 >= len(f.loca) {
		return nil, nil
	}
	start, end := f.loca[gid], f.loca[gid+1]
	if end <= start {
		return nil, nil
	}
	base := f.glyphOff + start
	d := f.data[base : f.glyphOff+end]
	if len(d) < 10 {
		return nil, fmt.Errorf("report: glyph %d header is truncated", gid)
	}
	numContours := int16(be16(d[0:2]))
	if numContours < 0 {
		// Composite glyphs are not produced by the embedded font. Drawing
		// nothing is a safe, non-panicking fallback.
		return nil, nil
	}
	if numContours == 0 {
		return nil, nil
	}
	count := int(numContours)
	p := 10
	if p+count*2 > len(d) {
		return nil, fmt.Errorf("report: glyph %d contour ends are truncated", gid)
	}
	endPts := make([]uint16, count)
	for i := 0; i < count; i++ {
		endPts[i] = be16(d[p:])
		p += 2
	}
	if endPts[count-1] == 0 {
		return nil, nil
	}
	numPoints := int(endPts[count-1]) + 1
	if p+2 > len(d) {
		return nil, fmt.Errorf("report: glyph %d instructions are truncated", gid)
	}
	instructionLen := int(be16(d[p:]))
	p += 2 + instructionLen
	if p > len(d) {
		return nil, fmt.Errorf("report: glyph %d instructions are truncated", gid)
	}
	flags := make([]byte, numPoints)
	for i := 0; i < numPoints; {
		if p >= len(d) {
			return nil, fmt.Errorf("report: glyph %d flags are truncated", gid)
		}
		flag := d[p]
		p++
		flags[i] = flag
		i++
		if flag&0x08 != 0 {
			if p >= len(d) {
				return nil, fmt.Errorf("report: glyph %d flag repeat is truncated", gid)
			}
			repeat := int(d[p])
			p++
			for k := 0; k < repeat && i < numPoints; k++ {
				flags[i] = flag
				i++
			}
		}
	}
	xs := make([]int32, numPoints)
	var acc int32
	for i := 0; i < numPoints; i++ {
		flag := flags[i]
		if flag&0x02 != 0 {
			if p >= len(d) {
				return nil, fmt.Errorf("report: glyph %d x coordinates are truncated", gid)
			}
			dx := int32(d[p])
			p++
			if flag&0x10 == 0 {
				dx = -dx
			}
			acc += dx
		} else if flag&0x10 == 0 {
			if p+2 > len(d) {
				return nil, fmt.Errorf("report: glyph %d x coordinates are truncated", gid)
			}
			acc += int32(int16(be16(d[p:])))
			p += 2
		}
		xs[i] = acc
	}
	ys := make([]int32, numPoints)
	acc = 0
	for i := 0; i < numPoints; i++ {
		flag := flags[i]
		if flag&0x04 != 0 {
			if p >= len(d) {
				return nil, fmt.Errorf("report: glyph %d y coordinates are truncated", gid)
			}
			dy := int32(d[p])
			p++
			if flag&0x20 == 0 {
				dy = -dy
			}
			acc += dy
		} else if flag&0x20 == 0 {
			if p+2 > len(d) {
				return nil, fmt.Errorf("report: glyph %d y coordinates are truncated", gid)
			}
			acc += int32(int16(be16(d[p:])))
			p += 2
		}
		ys[i] = acc
	}

	contours := make([][]rawPoint, 0, count)
	first := 0
	for _, last := range endPts {
		lastIdx := int(last)
		if lastIdx < first || lastIdx >= numPoints {
			return nil, fmt.Errorf("report: glyph %d contour point range is invalid", gid)
		}
		contour := make([]rawPoint, 0, lastIdx-first+1)
		for i := first; i <= lastIdx; i++ {
			contour = append(contour, rawPoint{
				x: float64(xs[i]), y: float64(ys[i]), on: flags[i]&0x01 != 0,
			})
		}
		contours = append(contours, contour)
		first = lastIdx + 1
	}
	return contours, nil
}

// glyphMask is a rasterized glyph in local pixel space. xoff/yoff are the
// offsets from the pen start and baseline.
type glyphMask struct {
	w, h       int
	xoff, yoff int
	advance    float64
	alpha      []uint8
}

func (f *fontFace) advanceFor(gid uint16, size int) float64 {
	if int(gid) >= len(f.advances) {
		return 0
	}
	return float64(f.advances[gid]) * float64(size) / f.unitsPerEm
}

// mask returns the cached anti-aliased glyph mask.
func (f *fontFace) mask(gid uint16, size int) *glyphMask {
	key := glyphKey{gid: gid, size: size}
	if cached, ok := f.cache.Load(key); ok {
		return cached.(*glyphMask)
	}
	mask := f.rasterize(gid, size)
	f.cache.Store(key, mask)
	return mask
}

func (f *fontFace) rasterize(gid uint16, size int) *glyphMask {
	scale := float64(size) / f.unitsPerEm
	mask := &glyphMask{advance: f.advanceFor(gid, size)}
	contours, err := f.glyphContours(gid)
	if err != nil || len(contours) == 0 {
		return mask
	}
	var polys [][]pixelPoint
	for _, contour := range contours {
		poly := flattenContour(contour, scale)
		if len(poly) >= 3 {
			polys = append(polys, poly)
		}
	}
	if len(polys) == 0 {
		return mask
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, poly := range polys {
		for _, p := range poly {
			minX = math.Min(minX, p.x)
			minY = math.Min(minY, p.y)
			maxX = math.Max(maxX, p.x)
			maxY = math.Max(maxY, p.y)
		}
	}
	xoff := int(math.Floor(minX)) - 1
	yoff := int(math.Floor(minY)) - 1
	w := int(math.Ceil(maxX)) - xoff + 2
	h := int(math.Ceil(maxY)) - yoff + 2
	if w <= 0 || h <= 0 || w > 4096 || h > 4096 {
		return mask
	}
	coverage := make([]float64, w*h)
	const subRows = 4
	for row := 0; row < h; row++ {
		for sub := 0; sub < subRows; sub++ {
			y := float64(yoff+row) + (float64(sub)+0.5)/float64(subRows)
			crossings := make([]crossing, 0, len(polys))
			for _, poly := range polys {
				last := poly[len(poly)-1]
				for i := 0; i < len(poly); i++ {
					p := poly[i]
					if p.y == last.y {
						last = p
						continue
					}
					var dir int
					var x float64
					if last.y <= y && y < p.y {
						dir = 1
						x = last.x + (y-last.y)*(p.x-last.x)/(p.y-last.y)
					} else if p.y <= y && y < last.y {
						dir = -1
						x = p.x + (y-p.y)*(last.x-p.x)/(last.y-p.y)
					} else {
						last = p
						continue
					}
					if x >= minX-1 && x <= maxX+1 {
						crossings = append(crossings, crossing{x: x, dir: dir})
					}
					last = p
				}
			}
			sort.Slice(crossings, func(i, j int) bool { return crossings[i].x < crossings[j].x })
			winding := 0
			spanStart := 0.0
			for _, c := range crossings {
				if winding == 0 {
					spanStart = c.x
				}
				winding += c.dir
				if winding == 0 && c.x > spanStart {
					addSpan(coverage, w, row, spanStart-float64(xoff), c.x-float64(xoff), subRows)
				}
			}
		}
	}
	mask.w, mask.h = w, h
	mask.xoff, mask.yoff = xoff, yoff
	mask.alpha = make([]uint8, w*h)
	for i, cov := range coverage {
		if cov <= 0 {
			continue
		}
		if cov > 1 {
			cov = 1
		}
		mask.alpha[i] = uint8(cov*255 + 0.5)
	}
	return mask
}

type crossing struct {
	x   float64
	dir int
}

// addSpan accumulates one scanline span into per-pixel coverage. Coverage is
// normalized by the number of vertical sub-rows.
func addSpan(coverage []float64, width, row int, x0, x1 float64, subRows int) {
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	start := int(math.Floor(x0))
	end := int(math.Ceil(x1))
	for px := start; px < end; px++ {
		if px < 0 || px >= width {
			continue
		}
		left := math.Max(x0, float64(px))
		right := math.Min(x1, float64(px+1))
		if right <= left {
			continue
		}
		coverage[row*width+px] += (right - left) / float64(subRows)
	}
}

// flattenContour expands implied on-curve points and flattens quadratic
// curves into line segments in pixel space (y grows downward from the
// baseline).
func flattenContour(contour []rawPoint, scale float64) []pixelPoint {
	if len(contour) == 0 {
		return nil
	}
	expanded := make([]rawPoint, 0, len(contour)*2)
	for i, p := range contour {
		if i > 0 && !contour[i-1].on && !p.on {
			prev := contour[i-1]
			expanded = append(expanded, rawPoint{x: (prev.x + p.x) / 2, y: (prev.y + p.y) / 2, on: true})
		}
		expanded = append(expanded, p)
	}
	if len(expanded) > 1 && !expanded[len(expanded)-1].on && !expanded[0].on {
		last := expanded[len(expanded)-1]
		first := expanded[0]
		expanded = append(expanded, rawPoint{x: (last.x + first.x) / 2, y: (last.y + first.y) / 2, on: true})
	}
	start := -1
	for i, p := range expanded {
		if p.on {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	if start > 0 {
		rotated := make([]rawPoint, 0, len(expanded))
		rotated = append(rotated, expanded[start:]...)
		rotated = append(rotated, expanded[:start]...)
		expanded = rotated
	}
	toPixel := func(p rawPoint) pixelPoint {
		return pixelPoint{x: p.x * scale, y: -p.y * scale}
	}
	out := make([]pixelPoint, 0, len(expanded)+8)
	current := toPixel(expanded[0])
	out = append(out, current)
	for i := 1; i < len(expanded); {
		p := expanded[i]
		if p.on {
			current = toPixel(p)
			out = append(out, current)
			i++
			continue
		}
		next := expanded[(i+1)%len(expanded)]
		control := toPixel(p)
		end := toPixel(next)
		segments := int(math.Ceil(math.Hypot(control.x-current.x, control.y-current.y) +
			math.Hypot(end.x-control.x, end.y-control.y)))
		if segments < 1 {
			segments = 1
		}
		if segments > 64 {
			segments = 64
		}
		for s := 1; s <= segments; s++ {
			t := float64(s) / float64(segments)
			mt := 1 - t
			out = append(out, pixelPoint{
				x: mt*mt*current.x + 2*mt*t*control.x + t*t*end.x,
				y: mt*mt*current.y + 2*mt*t*control.y + t*t*end.y,
			})
		}
		current = end
		i += 2
	}
	if len(out) > 0 {
		out = append(out, out[0])
	}
	return out
}

// measure returns the advance width of text in pixels.
func (f *fontFace) measure(text string, size int) float64 {
	total := 0.0
	for text != "" {
		_, rest, r, flag := regionflags.Next(text)
		text = rest
		if flag {
			total += float64(size + 3)
			continue
		}
		if r == '\n' {
			continue
		}
		total += f.advanceFor(f.glyphIndex(r), size)
	}
	return total
}

func (f *fontFace) ascentPixels(size int) float64 {
	return f.ascent * float64(size) / f.unitsPerEm
}

func (f *fontFace) descentPixels(size int) float64 {
	return -f.descent * float64(size) / f.unitsPerEm
}

// drawText draws one line at a top-left position and returns the pen x after
// the last glyph.
func (f *fontFace) drawText(dst *image.RGBA, x, top float64, text string, size int, col color.RGBA) float64 {
	baseline := top + f.ascentPixels(size)
	pen := x
	for text != "" {
		token, rest, r, flag := regionflags.Next(text)
		text = rest
		if flag {
			regionflags.Draw(dst, int(math.Round(pen)), int(top)+size/4, size+1, token)
			pen += float64(size + 3)
			continue
		}
		if r == '\n' {
			continue
		}
		gid := f.glyphIndex(r)
		mask := f.mask(gid, size)
		if mask != nil && mask.w > 0 && mask.h > 0 {
			ox := int(math.Round(pen)) + mask.xoff
			oy := int(math.Round(baseline)) + mask.yoff
			blendMask(dst, ox, oy, mask, col)
			if mask.advance == 0 {
				pen += mask.advance
				continue
			}
		}
		pen += f.advanceFor(gid, size)
	}
	return pen
}

func blendMask(dst *image.RGBA, x, y int, mask *glyphMask, col color.RGBA) {
	bounds := dst.Bounds()
	for row := 0; row < mask.h; row++ {
		dy := y + row
		if dy < bounds.Min.Y || dy >= bounds.Max.Y {
			continue
		}
		for colIdx := 0; colIdx < mask.w; colIdx++ {
			alpha := mask.alpha[row*mask.w+colIdx]
			if alpha == 0 {
				continue
			}
			dx := x + colIdx
			if dx < bounds.Min.X || dx >= bounds.Max.X {
				continue
			}
			offset := dy*dst.Stride + dx*4
			a := uint32(alpha)
			dst.Pix[offset] = uint8((uint32(col.R)*a + uint32(dst.Pix[offset])*(255-a)) / 255)
			dst.Pix[offset+1] = uint8((uint32(col.G)*a + uint32(dst.Pix[offset+1])*(255-a)) / 255)
			dst.Pix[offset+2] = uint8((uint32(col.B)*a + uint32(dst.Pix[offset+2])*(255-a)) / 255)
			dst.Pix[offset+3] = 255
		}
	}
}
