package report

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

const (
	modernAccentBarH  = 3
	footerMinH        = 46
	footerLineH       = 17
	footerPadY        = 7
	footerFontSize    = 11
)

// hGradRect paints a band-safe horizontal 3-stop brand gradient bar.
func (c sheetCanvas) hGradRect(x, y, w, h int) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	s := c.s()
	px, py, pw, ph := x*s, y*s, w*s, h*s
	b := c.img.Bounds()
	if py+ph <= b.Min.Y || py >= b.Max.Y {
		return
	}
	y0 := max(py, b.Min.Y)
	y1 := min(py+ph, b.Max.Y)
	x0 := max(px, b.Min.X)
	x1 := min(px+pw, b.Max.X)
	denom := float64(max(1, pw-1))
	for gx := x0; gx < x1; gx++ {
		col := hGradColor(c.pal, float64(gx-px)/denom)
		for gy := y0; gy < y1; gy++ {
			o := c.img.PixOffset(gx, gy)
			c.img.Pix[o] = col.R
			c.img.Pix[o+1] = col.G
			c.img.Pix[o+2] = col.B
			c.img.Pix[o+3] = 255
		}
	}
}

// topBarInfo captures structured header inputs for matrix and topology sheets.
type topBarInfo struct {
	title       string
	state       model.TaskState
	timestamp   string
	kpis        []summaryItem
	backends    []string
	sortTag     string
	pageTag     string
	plainSub    string
	contRight   string
	page        model.Page
	lang        string
}

// drawReportTopBar renders the unified first-page (54pt) or continuation-page
// (30pt) top header bar across modern, classic, and minimal styles.
func drawReportTopBar(c sheetCanvas, width int, info topBarInfo) int {
	pal := c.pal
	loc := localeFor(info.lang)
	const padX = matrixMargin
	innerW := width - 2*padX

	bg := pal.surface
	borderCol := pal.border
	if pal.style == model.ReportStyleClassic {
		bg = pal.headerBg
		borderCol = pal.borderStrong
	}

	if isContinuationPage(info.page) {
		c.rect(0, 0, width, matrixContHeaderH, bg)
		if pal.style == model.ReportStyleModern {
			c.hGradRect(0, 0, width, 2)
		}
		c.rect(0, matrixContHeaderH-1, width, 1, borderCol)

		rightW := 0
		if info.contRight != "" {
			rightText := fitW(c.face, info.contRight, 11, weightRegular, max(60, innerW/3))
			rightW = int(math.Ceil(c.face.measureW(rightText, 11, weightRegular))) + 12
			c.textRightMidW(width-padX, 1, matrixContHeaderH-2, 11, weightRegular, rightText, pal.subtle)
		}
		leftText := info.title + " · " + loc.pageOf(info.page.Index+1, max(1, info.page.TotalPages))
		c.textMidW(padX, 1, matrixContHeaderH-2, 13, weightSemiBold, fitW(c.face, leftText, 13, weightSemiBold, max(80, innerW-rightW)), pal.ink)
		return matrixContHeaderH
	}

	c.rect(0, 0, width, matrixHeaderH, bg)
	topOff := 0
	if pal.style == model.ReportStyleModern {
		c.hGradRect(0, 0, width, modernAccentBarH)
		topOff = modernAccentBarH
	}
	c.rect(0, matrixHeaderH-1, width, 1, borderCol)

	// Row 1: 16pt bold title + optional non-completed state pill on left; timestamp (+ page tag) on right.
	row1Y := topOff + 4
	row1H := 22
	rightMeta := info.timestamp
	if info.pageTag != "" {
		if rightMeta != "" {
			rightMeta = info.pageTag + "  |  " + rightMeta
		} else {
			rightMeta = info.pageTag
		}
	}
	tsW := 0
	if rightMeta != "" {
		tsW = int(math.Ceil(c.face.measureW(rightMeta, 11, weightRegular)))
		c.textRightMidW(width-padX, row1Y, row1H, 11, weightRegular, rightMeta, pal.subtle)
	}

	titleMaxW := max(80, innerW-tsW-14)
	stateBadgeW := 0
	stateLabel := ""
	if info.state != "" && info.state != model.TaskCompleted {
		stateLabel = TaskStateLabelLang(info.state, info.lang)
		stateBadgeW = int(math.Ceil(c.face.measureW(stateLabel, 11, weightSemiBold))) + 18
		titleMaxW = max(80, titleMaxW-stateBadgeW-8)
	}
	fittedTitle := fitW(c.face, info.title, 16, weightBold, titleMaxW)
	c.textMidW(padX, row1Y, row1H, 16, weightBold, fittedTitle, pal.ink)
	if stateLabel != "" {
		tw := int(math.Ceil(c.face.measureW(fittedTitle, 16, weightBold)))
		pc := pal.statePill(info.state)
		bx := padX + tw + 8
		bw := stateBadgeW - 4
		c.roundRectBorder(bx, row1Y+2, bw, 18, 4, pc.bg, pc.border)
		c.textCenterMidW(bx, bw, row1Y+2, 18, 11, weightSemiBold, stateLabel, pc.fg)
	}

	// Row 2: Structured KPI stats on left + backend pill(s) & sort tag on right (prevents "·" separator clashes).
	row2Y := topOff + 27
	row2H := 20
	rightEdge := width - padX

	if len(info.backends) > 0 || info.sortTag != "" {
		if info.sortTag != "" {
			sw := int(math.Ceil(c.face.measureW(info.sortTag, 11, weightMedium))) + 12
			if rightEdge-sw > padX+120 {
				sx := rightEdge - sw
				c.roundRectBorder(sx, row2Y+1, sw, 18, 4, pal.badgeNeutral.bg, pal.badgeNeutral.border)
				c.textCenterMidW(sx, sw, row2Y+1, 18, 11, weightMedium, info.sortTag, pal.badgeNeutral.fg)
				rightEdge = sx - 6
			}
		}
		if len(info.backends) > 0 {
			bText := loc.backendLabel(info.backends)
			maxBW := max(80, innerW/3)
			fittedB := fitW(c.face, bText, 11, weightMedium, maxBW-12)
			bw := int(math.Ceil(c.face.measureW(fittedB, 11, weightMedium))) + 14
			if rightEdge-bw > padX+100 {
				bx := rightEdge - bw
				c.roundRectBorder(bx, row2Y+1, bw, 18, 4, pal.badgeNeutral.bg, pal.badgeNeutral.border)
				c.textCenterMidW(bx, bw, row2Y+1, 18, 11, weightMedium, fittedB, pal.badgeNeutral.fg)
				rightEdge = bx - 8
			}
		}
	}

	leftMaxW := max(80, rightEdge-padX)
	if len(info.kpis) > 0 {
		cx := padX
		for i, it := range info.kpis {
			lblW := int(math.Ceil(c.face.measureW(it.label, 11, weightMedium)))
			valW := int(math.Ceil(c.face.measureW(it.val, 11, weightBold)))
			sepW := 0
			if i > 0 {
				sepW = 14
			}
			itemW := sepW + lblW + 4 + valW
			if cx+itemW > padX+leftMaxW {
				break
			}
			if i > 0 {
				c.rect(cx+6, row2Y+5, 1, 10, pal.borderStrong)
				cx += sepW
			}
			c.textMidW(cx, row2Y, row2H, 11, weightMedium, it.label, pal.muted)
			cx += lblW + 4
			valCol := it.col
			if valCol.A == 0 {
				valCol = pal.ink
			}
			c.textMidW(cx, row2Y, row2H, 11, weightBold, it.val, valCol)
			cx += valW
		}
	} else if info.plainSub != "" {
		c.textMidW(padX, row2Y, row2H, 12, weightMedium, fitW(c.face, info.plainSub, 12, weightMedium, leftMaxW), pal.muted)
	}

	return matrixHeaderH
}

// footerMeta holds the pre-formatted lines for the 2-line structured metadata footer.
type footerMeta struct {
	line1Tokens []string
	line2Left   string
	line2Right  string
}

// footerLayout holds the wrapped layout and exact logical height of a structured footer.
type footerLayout struct {
	line1Wrapped []string
	line2Left    string
	line2Right   string
	rightW       int
	height       int
}

// buildFooterMeta collects non-empty run metadata from ReportView.Meta,
// view.BackendNames, observed metrics, and Options into the structured 2-line footer.
func buildFooterMeta(v model.ReportView, opts Options, backends []string, extraNote string, kernelNote string) footerMeta {
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	maskIP := opts.maskIPEnabled()
	meta := v.Meta

	var line1 []string

	// 1. App version
	if meta != nil && strings.TrimSpace(meta.AppVersion) != "" {
		ver := strings.TrimSpace(meta.AppVersion)
		line1 = append(line1, loc.metaVersion+"="+ver)
	}

	// 2. Backends (+ versions when available)
	if len(backends) == 0 {
		for _, n := range v.Nodes {
			for _, m := range n.Metrics {
				if m.BackendID != "" && !slices.Contains(backends, m.BackendID) {
					backends = append(backends, m.BackendID)
				}
			}
		}
	}
	if len(backends) > 0 {
		var bParts []string
		for _, id := range backends {
			name := loc.localizeBackendName(strings.TrimSpace(v.BackendNames[id]))
			if name == "" {
				continue
			}
			ver := ""
			if meta != nil && len(meta.BackendVersions) > 0 {
				ver = strings.TrimSpace(meta.BackendVersions[id])
				if maskIP && ver != "" {
					ver = loc.maskBrackets(netinfo.Mask(ver))
				}
			}
			if ver != "" {
				bParts = append(bParts, fmt.Sprintf("%s(%s)", name, ver))
			} else {
				bParts = append(bParts, name)
			}
		}
		if len(bParts) > 0 {
			line1 = append(line1, loc.metaBackend+"="+strings.Join(bParts, loc.listSep))
		}
	}

	// 3. Total traffic bytes (only when > 0)
	if meta != nil && meta.TotalTrafficBytes > 0 {
		if tf := formatTrafficBytes(meta.TotalTrafficBytes); tf != "" {
			line1 = append(line1, loc.metaTraffic+"="+tf)
		}
	}

	// 4. Effective threads (Meta first, fallback to observed > 1 threads on bandwidth metrics)
	dlT, ulT := 0, 0
	if meta != nil {
		dlT = meta.DownloadThreads
		ulT = meta.UploadThreads
	}
	if dlT <= 0 && ulT <= 0 {
		for _, n := range v.Nodes {
			for _, m := range n.Metrics {
				if m.Threads <= 1 {
					continue
				}
				if m.ItemID == "bandwidth.download" || m.Kind == model.MetricDownload {
					if m.Threads > dlT {
						dlT = m.Threads
					}
				} else if m.ItemID == "bandwidth.upload" || m.Kind == model.MetricUpload {
					if m.Threads > ulT {
						ulT = m.Threads
					}
				}
			}
		}
	}
	if dlT > 0 || ulT > 0 {
		var tParts []string
		if dlT > 0 {
			tParts = append(tParts, fmt.Sprintf("↓%d", dlT))
		}
		if ulT > 0 {
			tParts = append(tParts, fmt.Sprintf("↑%d", ulT))
		}
		line1 = append(line1, loc.metaThreads+"="+strings.Join(tParts, " "))
	}

	// 5. Sort order: explicit opts.SortBy (including "original") always wins over Meta.SortBy.
	rawOptSort := strings.ToLower(strings.TrimSpace(opts.SortBy))
	sortBy := ""
	if rawOptSort != "" && model.ValidSortBy(rawOptSort) {
		sortBy = rawOptSort
	} else if meta != nil && strings.TrimSpace(meta.SortBy) != "" && model.ValidSortBy(meta.SortBy) {
		sortBy = strings.ToLower(strings.TrimSpace(meta.SortBy))
	} else if meta != nil {
		sortBy = model.SortOriginal
	}
	if sortBy != "" && (sortBy != model.SortOriginal || meta != nil) {
		if sl := sortByFooterLabelLang(sortBy, lang); sl != "" {
			line1 = append(line1, loc.metaSort+"="+sl)
		}
	}

	// 6. Elapsed time (ONLY when HasElapsed is explicitly true!)
	if meta != nil && meta.HasElapsed {
		line1 = append(line1, loc.metaElapsed+"="+formatElapsedShort(meta.ElapsedSeconds))
	}

	// 7. Ping count (only when > 0)
	if meta != nil && meta.PingCount > 0 {
		line1 = append(line1, fmt.Sprintf("%s=%d%s", loc.metaPing, meta.PingCount, loc.pingUnitSuffix))
	}

	// 8. Filter summary (only when non-empty; IP-masked under maskIP)
	if meta != nil && strings.TrimSpace(meta.FilterSummary) != "" {
		fs := strings.TrimSpace(meta.FilterSummary)
		if maskIP {
			fs = loc.maskBrackets(netinfo.Mask(fs))
		}
		line1 = append(line1, loc.metaFilter+"="+fs)
	}

	// Optional single-node kernel note
	if strings.TrimSpace(kernelNote) != "" {
		line1 = append(line1, strings.TrimSpace(kernelNote))
	}

	// Line 2: timestamp, brand/custom footer, disclaimer; right-aligned total nodes.
	var line2Parts []string
	if !v.GeneratedAt.IsZero() {
		line2Parts = append(line2Parts, loc.metaTested+"="+v.GeneratedAt.Format(reportTimestampFormat))
	}
	brand := opts.effectiveBrand()
	custom := opts.effectiveFooter()
	if custom == "" && extraNote != "" {
		custom = extraNote
	}
	if brand != "" {
		if custom != "" {
			line2Parts = append(line2Parts, brand+" · "+custom)
		} else {
			line2Parts = append(line2Parts, brand)
		}
	} else if custom != "" {
		line2Parts = append(line2Parts, custom)
	}
	line2Parts = append(line2Parts, loc.metaDisclaimer)

	totalNodes := max(v.Page.Total, len(v.Nodes))
	return footerMeta{
		line1Tokens: line1,
		line2Left:   strings.Join(line2Parts, " · "),
		line2Right:  loc.totalNodesFooter(totalNodes),
	}
}

func measureStructuredFooter(face *fontFace, width int, fm footerMeta) footerLayout {
	innerW := max(160, width-2*matrixMargin)
	var wrapped1 []string
	if len(fm.line1Tokens) > 0 {
		cur := ""
		const sep = "  "
		for _, tok := range fm.line1Tokens {
			if cur == "" {
				cur = tok
				continue
			}
			cand := cur + sep + tok
			if face.measureW(cand, footerFontSize, weightMedium) <= float64(innerW) {
				cur = cand
			} else {
				wrapped1 = append(wrapped1, cur)
				cur = tok
			}
		}
		if cur != "" {
			wrapped1 = append(wrapped1, cur)
		}
		// Cap line 1 to at most 2 wrapped lines so extreme filter text never bloats height.
		if len(wrapped1) > 2 {
			wrapped1 = []string{wrapped1[0], fitW(face, strings.Join(wrapped1[1:], sep), footerFontSize, weightMedium, innerW)}
		}
	}

	rightW := 0
	if fm.line2Right != "" {
		rightW = int(math.Ceil(face.measureW(fm.line2Right, footerFontSize, weightMedium))) + 14
	}
	maxLeft2 := max(100, innerW-rightW)
	line2Left := fitW(face, fm.line2Left, footerFontSize, weightRegular, maxLeft2)

	totalLines := len(wrapped1) + 1
	h := max(footerMinH, footerPadY*2+totalLines*footerLineH+max(0, totalLines-1)*2)
	if len(wrapped1) == 0 {
		h = max(34, footerPadY*2+footerLineH)
	}
	return footerLayout{
		line1Wrapped: wrapped1,
		line2Left:    line2Left,
		line2Right:   fm.line2Right,
		rightW:       rightW,
		height:       h,
	}
}

// drawStructuredFooter paints the full-width 2-line structured metadata footer
// starting at logical y and returns its height.
func drawStructuredFooter(c sheetCanvas, width, y int, fl footerLayout) int {
	pal := c.pal
	if c.img != nil {
		b := c.img.Bounds()
		s := c.s()
		if (y+fl.height)*s > b.Min.Y && y*s < b.Max.Y {
			c.rect(0, y, width, fl.height, pal.footerBg)
			topRule := pal.border
			if pal.style == model.ReportStyleMinimal {
				topRule = pal.rule
			} else if pal.style == model.ReportStyleClassic {
				topRule = pal.borderStrong
			}
			c.rect(0, y, width, 1, topRule)

			curY := y + footerPadY
			for _, line := range fl.line1Wrapped {
				c.textMidW(matrixMargin, curY, footerLineH, footerFontSize, weightMedium, line, pal.inkSecondary)
				curY += footerLineH + 2
			}
			if fl.line2Right != "" {
				c.textRightMidW(width-matrixMargin, curY, footerLineH, footerFontSize, weightMedium, fl.line2Right, pal.muted)
			}
			c.textMidW(matrixMargin, curY, footerLineH, footerFontSize, weightRegular, fl.line2Left, pal.subtle)
		}
	}
	return fl.height
}
