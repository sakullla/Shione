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

const (
	weightRegular  = 400
	weightMedium   = 500
	weightSemiBold = 600
	weightBold     = 700

	// maxGlyphCacheEntries bounds long-running memory growth across mixed font
	// sizes, weights and CJK glyph sets.
	maxGlyphCacheEntries = 4096
)

type avarPair struct {
	from, to float64
}

type gvarInfo struct {
	off          uint32
	length       uint32
	axisCount    int
	sharedTuples [][]float64
	offsets      []uint32
	dataOff      uint32
}

// fontFace is a deliberately small TrueType reader. It supports the subset of
// sfnt needed to rasterize left-to-right glyphs: cmap format 4 and 12, glyf
// outline contours, hmtx advances, hhea vertical metrics, and OpenType variable
// font weight variation (fvar/avar/gvar/HVAR) so Noto Sans SC renders in true
// Regular/Medium/SemiBold/Bold weights instead of the hairline 100 master.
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

	// Single-axis (wght) variable font metadata.
	hasVar      bool
	wghtMin     float64
	wghtDef     float64
	wghtMax     float64
	avarMap     []avarPair
	gvar        *gvarInfo
	hvarDeltas  []int16
	hvarRegPeak float64

	cacheMu    sync.RWMutex
	cache      map[glyphKey]*glyphMask
	cacheLimit int
}

type glyphKey struct {
	gid    uint16
	size   int
	weight int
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
	f := &fontFace{
		data:       data,
		tables:     make(map[string]fontTable, numTables),
		cache:      make(map[glyphKey]*glyphMask, 256),
		cacheLimit: maxGlyphCacheEntries,
	}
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
	f.parseVariations()
	return f, nil
}

// parseVariations reads fvar, avar, gvar and HVAR when present so variable
// fonts with a wght axis render authentic Regular/Medium/SemiBold/Bold weights.
func (f *fontFace) parseVariations() {
	fvar, ok := f.tables["fvar"]
	if !ok || fvar.length < 16 {
		return
	}
	d := f.data[fvar.off : fvar.off+fvar.length]
	axisOff := int(be16(d[4:6]))
	axisCount := int(be16(d[8:10]))
	axisSize := int(be16(d[10:12]))
	if axisCount < 1 || axisSize < 20 || axisOff+axisSize > len(d) {
		return
	}
	if string(d[axisOff:axisOff+4]) != "wght" {
		return
	}
	f.wghtMin = float64(int32(be32(d[axisOff+4:]))) / 65536.0
	f.wghtDef = float64(int32(be32(d[axisOff+8:]))) / 65536.0
	f.wghtMax = float64(int32(be32(d[axisOff+12:]))) / 65536.0

	if avar, ok := f.tables["avar"]; ok && avar.length >= 10 {
		ad := f.data[avar.off : avar.off+avar.length]
		cnt := int(be16(ad[8:10]))
		if 10+cnt*4 <= len(ad) {
			f.avarMap = make([]avarPair, cnt)
			for i := 0; i < cnt; i++ {
				p := 10 + i*4
				f.avarMap[i] = avarPair{
					from: float64(int16(be16(ad[p:]))) / 16384.0,
					to:   float64(int16(be16(ad[p+2:]))) / 16384.0,
				}
			}
		}
	}

	if gv, ok := f.tables["gvar"]; ok && gv.length >= 20 {
		gd := f.data[gv.off : gv.off+gv.length]
		ac := int(be16(gd[4:6]))
		sharedCnt := int(be16(gd[6:8]))
		sharedOff := be32(gd[8:12])
		glyphCnt := int(be16(gd[12:14]))
		flags := be16(gd[14:16])
		dataOff := be32(gd[16:20])
		info := &gvarInfo{
			off:       gv.off,
			length:    gv.length,
			axisCount: ac,
			dataOff:   dataOff,
		}
		if ac > 0 && uint64(sharedOff)+uint64(sharedCnt*ac*2) <= uint64(len(gd)) {
			info.sharedTuples = make([][]float64, sharedCnt)
			for i := 0; i < sharedCnt; i++ {
				tuple := make([]float64, ac)
				for a := 0; a < ac; a++ {
					pos := sharedOff + uint32((i*ac+a)*2)
					tuple[a] = float64(int16(be16(gd[pos:]))) / 16384.0
				}
				info.sharedTuples[i] = tuple
			}
		}
		offCount := glyphCnt + 1
		if flags&1 == 0 {
			if 20+offCount*2 <= len(gd) {
				info.offsets = make([]uint32, offCount)
				for i := 0; i < offCount; i++ {
					info.offsets[i] = uint32(be16(gd[20+i*2:])) * 2
				}
			}
		} else {
			if 20+offCount*4 <= len(gd) {
				info.offsets = make([]uint32, offCount)
				for i := 0; i < offCount; i++ {
					info.offsets[i] = be32(gd[20+i*4:])
				}
			}
		}
		if len(info.offsets) == offCount {
			f.gvar = info
			f.hasVar = true
		}
	}

	if hv, ok := f.tables["HVAR"]; ok && hv.length >= 20 {
		hd := f.data[hv.off : hv.off+hv.length]
		ivsOff := be32(hd[4:8])
		advMapOff := be32(hd[8:12])
		if advMapOff == 0 && ivsOff+8 <= hv.length {
			regOff := be32(hd[ivsOff+2:])
			ivdCnt := int(be16(hd[ivsOff+6:]))
			if ivdCnt >= 1 && ivsOff+regOff+10 <= hv.length && ivsOff+12 <= hv.length {
				rc := int(be16(hd[ivsOff+regOff+2:]))
				if rc >= 1 {
					f.hvarRegPeak = float64(int16(be16(hd[ivsOff+regOff+6:]))) / 16384.0
				}
				doff := be32(hd[ivsOff+8:])
				dp := ivsOff + doff
				if dp+6 <= hv.length {
					itemCnt := int(be16(hd[dp:]))
					wdc := int(be16(hd[dp+2:]))
					rcnt := int(be16(hd[dp+4:]))
					wordCount := wdc & 0x7FFF
					longWords := (wdc & 0x8000) != 0
					if !longWords && wordCount == 1 && rcnt == 1 {
						deltasStart := dp + 6 + uint32(rcnt)*2
						if deltasStart+uint32(itemCnt*2) <= hv.length {
							f.hvarDeltas = make([]int16, itemCnt)
							for i := 0; i < itemCnt; i++ {
								f.hvarDeltas[i] = int16(be16(hd[deltasStart+uint32(i*2):]))
							}
						}
					}
				}
			}
		}
	}
}

func (f *fontFace) normalizeWeight(weight int) float64 {
	if !f.hasVar || weight <= 0 {
		return 0
	}
	w := float64(weight)
	if w < f.wghtMin {
		w = f.wghtMin
	}
	if w > f.wghtMax {
		w = f.wghtMax
	}
	var u float64
	if w > f.wghtDef && f.wghtMax > f.wghtDef {
		u = (w - f.wghtDef) / (f.wghtMax - f.wghtDef)
	} else if w < f.wghtDef && f.wghtDef > f.wghtMin {
		u = (w - f.wghtDef) / (f.wghtDef - f.wghtMin)
	}
	if len(f.avarMap) >= 2 {
		for i := 1; i < len(f.avarMap); i++ {
			a, b := f.avarMap[i-1], f.avarMap[i]
			if u <= b.from {
				if b.from == a.from {
					return b.to
				}
				return a.to + (u-a.from)*(b.to-a.to)/(b.from-a.from)
			}
		}
		return f.avarMap[len(f.avarMap)-1].to
	}
	return u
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

// applyGvar applies single-axis wght variations (including TrueType IUP) to
// glyph contours in font units.
func (f *fontFace) applyGvar(gid uint16, weight int, contours [][]rawPoint) {
	if !f.hasVar || f.gvar == nil || len(contours) == 0 {
		return
	}
	n := f.normalizeWeight(weight)
	if n == 0 {
		return
	}
	gv := f.gvar
	if int(gid)+1 >= len(gv.offsets) {
		return
	}
	start, end := gv.offsets[gid], gv.offsets[gid+1]
	if end <= start {
		return
	}
	base := uint64(gv.off) + uint64(gv.dataOff) + uint64(start)
	limit := uint64(gv.off) + uint64(gv.dataOff) + uint64(end)
	if limit > uint64(len(f.data)) || limit-base < 4 {
		return
	}
	d := f.data[base:limit]
	tvCountRaw := be16(d[0:2])
	tvCount := int(tvCountRaw & 0x0FFF)
	hasSharedPts := (tvCountRaw & 0x8000) != 0
	serialOff := int(be16(d[2:4]))
	if serialOff > len(d) || tvCount == 0 {
		return
	}

	numOutline := 0
	for _, c := range contours {
		numOutline += len(c)
	}
	numTotal := numOutline + 4
	origX := make([]float64, numOutline)
	origY := make([]float64, numOutline)
	idx := 0
	for _, c := range contours {
		for _, pt := range c {
			origX[idx] = pt.x
			origY[idx] = pt.y
			idx++
		}
	}
	accX := make([]float64, numOutline)
	accY := make([]float64, numOutline)

	serPos := serialOff
	var sharedPts []int
	sharedAll := true
	if hasSharedPts {
		sharedPts, sharedAll, serPos = decodePointNumbers(d, serPos)
	}

	hdrPos := 4
	for t := 0; t < tvCount; t++ {
		if hdrPos+4 > len(d) {
			break
		}
		varSize := int(be16(d[hdrPos:]))
		tupleIdx := be16(d[hdrPos+2:])
		hdrPos += 4

		var peak float64
		if tupleIdx&0x8000 != 0 {
			if hdrPos+gv.axisCount*2 > len(d) {
				break
			}
			peak = float64(int16(be16(d[hdrPos:]))) / 16384.0
			hdrPos += gv.axisCount * 2
		} else {
			si := int(tupleIdx & 0x0FFF)
			if si < len(gv.sharedTuples) && len(gv.sharedTuples[si]) > 0 {
				peak = gv.sharedTuples[si][0]
			}
		}

		startCoord, endCoord := 0.0, peak
		if peak < 0 {
			startCoord, endCoord = peak, 0.0
		}
		if tupleIdx&0x4000 != 0 {
			if hdrPos+gv.axisCount*4 > len(d) {
				break
			}
			startCoord = float64(int16(be16(d[hdrPos:]))) / 16384.0
			hdrPos += gv.axisCount * 2
			endCoord = float64(int16(be16(d[hdrPos:]))) / 16384.0
			hdrPos += gv.axisCount * 2
		}

		sliceStart := serPos
		sliceEnd := serPos + varSize
		serPos = sliceEnd
		if sliceEnd > len(d) {
			break
		}

		scalar := 1.0
		if peak != 0 {
			if n < startCoord || n > endCoord {
				scalar = 0
			} else if n == peak {
				scalar = 1
			} else if n < peak {
				if peak == startCoord {
					scalar = 0
				} else {
					scalar = (n - startCoord) / (peak - startCoord)
				}
			} else {
				if endCoord == peak {
					scalar = 0
				} else {
					scalar = (endCoord - n) / (endCoord - peak)
				}
			}
		}
		if scalar == 0 {
			continue
		}

		p := sliceStart
		pts := sharedPts
		allPts := sharedAll
		if tupleIdx&0x2000 != 0 {
			pts, allPts, p = decodePointNumbers(d, p)
		}
		deltaCount := numTotal
		if !allPts {
			deltaCount = len(pts)
		}
		dxVals, p2 := decodePackedDeltas(d, p, sliceEnd, deltaCount)
		dyVals, _ := decodePackedDeltas(d, p2, sliceEnd, deltaCount)

		if allPts {
			for i := 0; i < numOutline && i < len(dxVals) && i < len(dyVals); i++ {
				accX[i] += scalar * float64(dxVals[i])
				accY[i] += scalar * float64(dyVals[i])
			}
		} else {
			tdx := make([]float64, numOutline)
			tdy := make([]float64, numOutline)
			touched := make([]bool, numOutline)
			for i, ptIdx := range pts {
				if ptIdx >= 0 && ptIdx < numOutline && i < len(dxVals) && i < len(dyVals) {
					tdx[ptIdx] = float64(dxVals[i])
					tdy[ptIdx] = float64(dyVals[i])
					touched[ptIdx] = true
				}
			}
			first := 0
			for _, c := range contours {
				last := first + len(c) - 1
				applyIUP(origX, tdx, touched, first, last)
				applyIUP(origY, tdy, touched, first, last)
				first = last + 1
			}
			for i := 0; i < numOutline; i++ {
				accX[i] += scalar * tdx[i]
				accY[i] += scalar * tdy[i]
			}
		}
	}

	idx = 0
	for ci := range contours {
		for pi := range contours[ci] {
			contours[ci][pi].x += accX[idx]
			contours[ci][pi].y += accY[idx]
			idx++
		}
	}
}

func decodePointNumbers(d []byte, p int) ([]int, bool, int) {
	if p >= len(d) {
		return nil, true, p
	}
	b := d[p]
	p++
	if b == 0 {
		return nil, true, p
	}
	total := int(b)
	if b&0x80 != 0 {
		if p >= len(d) {
			return nil, true, p
		}
		total = (int(b&0x7F) << 8) | int(d[p])
		p++
	}
	pts := make([]int, 0, total)
	cur := 0
	for len(pts) < total && p < len(d) {
		hdr := d[p]
		p++
		words := (hdr & 0x80) != 0
		run := int(hdr&0x7F) + 1
		for k := 0; k < run && len(pts) < total; k++ {
			if words {
				if p+2 > len(d) {
					return pts, false, len(d)
				}
				cur += int(be16(d[p:]))
				p += 2
			} else {
				if p >= len(d) {
					return pts, false, len(d)
				}
				cur += int(d[p])
				p++
			}
			pts = append(pts, cur)
		}
	}
	return pts, false, p
}

func decodePackedDeltas(d []byte, p, limit, count int) ([]int32, int) {
	out := make([]int32, 0, count)
	for len(out) < count && p < limit {
		hdr := d[p]
		p++
		run := int(hdr&0x3F) + 1
		if hdr&0x80 != 0 {
			for k := 0; k < run && len(out) < count; k++ {
				out = append(out, 0)
			}
		} else if hdr&0x40 != 0 {
			for k := 0; k < run && len(out) < count; k++ {
				if p+2 > limit {
					return out, limit
				}
				out = append(out, int32(int16(be16(d[p:]))))
				p += 2
			}
		} else {
			for k := 0; k < run && len(out) < count; k++ {
				if p >= limit {
					return out, limit
				}
				out = append(out, int32(int8(d[p])))
				p++
			}
		}
	}
	return out, p
}

func applyIUP(orig, delta []float64, touched []bool, first, last int) {
	if last < first {
		return
	}
	var ti []int
	for i := first; i <= last; i++ {
		if touched[i] {
			ti = append(ti, i)
		}
	}
	if len(ti) == 0 {
		return
	}
	if len(ti) == 1 {
		d := delta[ti[0]]
		for i := first; i <= last; i++ {
			delta[i] = d
		}
		return
	}
	n := last - first + 1
	for idx := 0; idx < len(ti); idx++ {
		i1 := ti[idx]
		i2 := ti[(idx+1)%len(ti)]
		c1, c2 := orig[i1], orig[i2]
		d1, d2 := delta[i1], delta[i2]
		k := first + (i1-first+1)%n
		for k != i2 {
			c := orig[k]
			switch {
			case c1 == c2:
				if d1 == d2 {
					delta[k] = d1
				}
			case c1 < c2:
				if c <= c1 {
					delta[k] = d1
				} else if c >= c2 {
					delta[k] = d2
				} else {
					delta[k] = d1 + (c-c1)*(d2-d1)/(c2-c1)
				}
			default:
				if c >= c1 {
					delta[k] = d1
				} else if c <= c2 {
					delta[k] = d2
				} else {
					delta[k] = d1 + (c-c1)*(d2-d1)/(c2-c1)
				}
			}
			k = first + (k-first+1)%n
		}
	}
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
	return f.advanceForW(gid, size, weightRegular)
}

func (f *fontFace) advanceForW(gid uint16, size, weight int) float64 {
	if int(gid) >= len(f.advances) {
		return 0
	}
	adv := float64(f.advances[gid])
	if f.hasVar && int(gid) < len(f.hvarDeltas) && f.hvarRegPeak > 0 {
		n := f.normalizeWeight(weight)
		adv += float64(f.hvarDeltas[gid]) * (n / f.hvarRegPeak)
	}
	return adv * float64(size) / f.unitsPerEm
}

// mask returns the cached anti-aliased glyph mask at Regular weight.
func (f *fontFace) mask(gid uint16, size int) *glyphMask {
	return f.maskW(gid, size, weightRegular)
}

func (f *fontFace) maskW(gid uint16, size, weight int) *glyphMask {
	if weight <= 0 {
		weight = weightRegular
	}
	key := glyphKey{gid: gid, size: size, weight: weight}
	f.cacheMu.RLock()
	cached, ok := f.cache[key]
	f.cacheMu.RUnlock()
	if ok {
		return cached
	}
	mask := f.rasterizeW(gid, size, weight)
	f.cacheMu.Lock()
	if existing, ok := f.cache[key]; ok {
		f.cacheMu.Unlock()
		return existing
	}
	limit := f.cacheLimit
	if limit <= 0 {
		limit = maxGlyphCacheEntries
	}
	if len(f.cache) >= limit {
		clear(f.cache)
	}
	f.cache[key] = mask
	f.cacheMu.Unlock()
	return mask
}

func (f *fontFace) cacheLen() int {
	f.cacheMu.RLock()
	n := len(f.cache)
	f.cacheMu.RUnlock()
	return n
}

func (f *fontFace) rasterizeW(gid uint16, size, weight int) *glyphMask {
	scale := float64(size) / f.unitsPerEm
	mask := &glyphMask{advance: f.advanceForW(gid, size, weight)}
	contours, err := f.glyphContours(gid)
	if err != nil || len(contours) == 0 {
		return mask
	}
	f.applyGvar(gid, weight, contours)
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
	const subRows = 8
	crossings := make([]crossing, 0, max(8, len(polys)*2))
	for row := 0; row < h; row++ {
		for sub := 0; sub < subRows; sub++ {
			y := float64(yoff+row) + (float64(sub)+0.5)/float64(subRows)
			crossings = crossings[:0]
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

// measure returns the advance width of text in pixels at Regular weight.
func (f *fontFace) measure(text string, size int) float64 {
	return f.measureW(text, size, weightRegular)
}

func (f *fontFace) measureW(text string, size, weight int) float64 {
	return f.measureWScaled(text, size, weight, 1)
}

func flagWidthFor(size, scale int) int {
	if scale <= 0 {
		scale = 1
	}
	return size + 4*scale
}

func flagAdvanceFor(size, scale int) float64 {
	if scale <= 0 {
		scale = 1
	}
	return float64(size + 7*scale)
}

func (f *fontFace) measureWScaled(text string, size, weight, scale int) float64 {
	if scale <= 0 {
		scale = 1
	}
	total := 0.0
	var prevRune rune
	hasPrev := false
	for text != "" {
		_, rest, r, flag := nextTextToken(text)
		text = rest
		if flag {
			if hasPrev && prevRune != ' ' && prevRune != '\t' && prevRune != '\n' {
				total += float64(2 * scale)
			}
			total += flagAdvanceFor(size, scale)
			prevRune = ' '
			hasPrev = true
			continue
		}
		if r == '\n' || r == '\r' || r < 0x20 || isZeroWidthEmojiModifier(r) {
			continue
		}
		if isSupportedEmoji(r) {
			total += emojiAdvanceFor(size, scale)
			prevRune = r
			hasPrev = true
			continue
		}
		gid := f.glyphIndex(r)
		if gid == 0 {
			if fb, ok := fallbackGlyphText(r); ok {
				total += f.measureFallbackText(fb, size, weight, scale)
				prevRune = r
				hasPrev = true
				continue
			}
			total += fallbackGlyphAdvanceFor(size, scale)
			prevRune = r
			hasPrev = true
			continue
		}
		total += f.advanceForW(gid, size, weight)
		prevRune = r
		hasPrev = true
	}
	return total
}

func (f *fontFace) measureFallbackText(text string, size, weight, scale int) float64 {
	total := 0.0
	for _, r := range text {
		gid := f.glyphIndex(r)
		if gid == 0 {
			total += fallbackGlyphAdvanceFor(size, scale)
			continue
		}
		total += f.advanceForW(gid, size, weight)
	}
	return total
}

func (f *fontFace) drawFallbackText(dst *image.RGBA, pen, baseline float64, text string, size, weight, scale int, col color.RGBA) float64 {
	for _, r := range text {
		gid := f.glyphIndex(r)
		if gid == 0 {
			drawMissingGlyphFallback(dst, pen, baseline, size, scale, col)
			pen += fallbackGlyphAdvanceFor(size, scale)
			continue
		}
		mask := f.maskW(gid, size, weight)
		if mask != nil && mask.w > 0 && mask.h > 0 {
			ox := int(math.Round(pen)) + mask.xoff
			oy := int(math.Round(baseline)) + mask.yoff
			blendMask(dst, ox, oy, mask, col)
			if mask.advance == 0 {
				pen += mask.advance
				continue
			}
		}
		pen += f.advanceForW(gid, size, weight)
	}
	return pen
}

func (f *fontFace) ascentPixels(size int) float64 {
	return f.ascent * float64(size) / f.unitsPerEm
}

func (f *fontFace) descentPixels(size int) float64 {
	return -f.descent * float64(size) / f.unitsPerEm
}

// centerTop returns the top coordinate that visually centers a single line of
// text (CJK + Latin caps) inside [boxY, boxY+boxH].
func (f *fontFace) centerTop(boxY, boxH, size int) float64 {
	// Visual ink of Noto Sans SC spans roughly [baseline-0.78*size, baseline+0.08*size],
	// centered at baseline - 0.35*size. Since baseline = top + ascentPixels(size),
	// visual center = top + ascentPixels(size) - 0.35*size.
	visCenterOffset := f.ascentPixels(size) - 0.35*float64(size)
	return float64(boxY) + float64(boxH)/2.0 - visCenterOffset
}

// drawText draws one line at a top-left position in Regular weight.
func (f *fontFace) drawText(dst *image.RGBA, x, top float64, text string, size int, col color.RGBA) float64 {
	return f.drawTextW(dst, x, top, text, size, weightRegular, col)
}

// drawTextW draws one line at a top-left position with the requested font weight
// and returns the pen x after the last glyph.
func (f *fontFace) drawTextW(dst *image.RGBA, x, top float64, text string, size, weight int, col color.RGBA) float64 {
	return f.drawTextWScaled(dst, x, top, text, size, weight, 1, col, color.RGBA{})
}

// drawTextWScaled draws one line at physical pixel size and HiDPI scale factor,
// rasterizing TrueType outlines natively at physical resolution and rendering
// regional indicator flags with proportional HiDPI dimensions and border styling.
func (f *fontFace) drawTextWScaled(dst *image.RGBA, x, top float64, text string, size, weight, scale int, col, flagBorder color.RGBA) float64 {
	if dst == nil || text == "" {
		return x
	}
	if scale <= 0 {
		scale = 1
	}
	baseline := top + f.ascentPixels(size)
	b := dst.Bounds()
	pad := float64(2 * scale)
	if top > float64(b.Max.Y)+pad || baseline+f.descentPixels(size) < float64(b.Min.Y)-pad {
		return x
	}
	pen := x
	var prevRune rune
	hasPrev := false
	for text != "" {
		token, rest, r, flag := nextTextToken(text)
		text = rest
		if flag {
			drawX := pen
			if hasPrev {
				if prevRune != ' ' && prevRune != '\t' && prevRune != '\n' {
					pen += float64(2 * scale)
					drawX = pen
				} else {
					// Optically center inline flags inside their advance box when
					// preceded by whitespace so left/right gaps match symmetrically
					// (e.g. "解锁 🇺🇸 US · DNS?") while line-start flags stay flush.
					drawX = pen + (flagAdvanceFor(size, scale)-float64(flagWidthFor(size, scale)))*0.5
				}
			}
			fw := flagWidthFor(size, scale)
			fh := max(1, (fw*3+2)/4)
			fy := int(math.Round(baseline - 0.38*float64(size) - float64(fh)/2.0))
			regionflags.DrawWithOptions(dst, int(math.Round(drawX)), fy, fw, token, regionflags.DrawOptions{
				Scale:       scale,
				BorderColor: flagBorder,
			})
			pen += flagAdvanceFor(size, scale)
			prevRune = ' '
			hasPrev = true
			continue
		}
		if r == '\n' || r == '\r' || r < 0x20 || isZeroWidthEmojiModifier(r) {
			continue
		}
		if drawEmojiIcon(dst, pen, baseline, size, scale, r, col) {
			pen += emojiAdvanceFor(size, scale)
			prevRune = r
			hasPrev = true
			continue
		}
		gid := f.glyphIndex(r)
		if gid == 0 {
			if fb, ok := fallbackGlyphText(r); ok {
				pen = f.drawFallbackText(dst, pen, baseline, fb, size, weight, scale, col)
				prevRune = r
				hasPrev = true
				continue
			}
			drawMissingGlyphFallback(dst, pen, baseline, size, scale, col)
			pen += fallbackGlyphAdvanceFor(size, scale)
			prevRune = r
			hasPrev = true
			continue
		}
		mask := f.maskW(gid, size, weight)
		if mask != nil && mask.w > 0 && mask.h > 0 {
			ox := int(math.Round(pen)) + mask.xoff
			oy := int(math.Round(baseline)) + mask.yoff
			blendMask(dst, ox, oy, mask, col)
			if mask.advance == 0 {
				pen += mask.advance
				prevRune = r
				hasPrev = true
				continue
			}
		}
		pen += f.advanceForW(gid, size, weight)
		prevRune = r
		hasPrev = true
	}
	return pen
}

func blendMask(dst *image.RGBA, x, y int, mask *glyphMask, col color.RGBA) {
	if dst == nil || mask == nil || col.A == 0 {
		return
	}
	bounds := dst.Bounds()
	colA := uint32(col.A)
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
			a := uint32(alpha)
			if colA < 255 {
				a = (a*colA + 127) / 255
				if a == 0 {
					continue
				}
			}
			inv := 255 - a
			offset := dst.PixOffset(dx, dy)
			dst.Pix[offset] = uint8((uint32(col.R)*a + uint32(dst.Pix[offset])*inv + 127) / 255)
			dst.Pix[offset+1] = uint8((uint32(col.G)*a + uint32(dst.Pix[offset+1])*inv + 127) / 255)
			dst.Pix[offset+2] = uint8((uint32(col.B)*a + uint32(dst.Pix[offset+2])*inv + 127) / 255)
			dst.Pix[offset+3] = 255
		}
	}
}
