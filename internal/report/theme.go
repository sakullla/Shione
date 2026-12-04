package report

import (
	"image/color"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

type pillColors struct {
	bg, border, fg, dot color.RGBA
}

type badgeColors struct {
	bg, border, fg color.RGBA
}

// reportPalette holds all theme-specific surface, border, typography, accent,
// and semantic badge colors so rendering has zero mutable package globals.
type reportPalette struct {
	dark bool

	paper         color.RGBA // Outer canvas background (also used for banded PNG clear)
	surface       color.RGBA // Elevated card & top header background
	surfaceSubtle color.RGBA // Table header / subtle chip fill
	rowStripe     color.RGBA // Alternating table row fill
	plotBg        color.RGBA // Speed chart plot interior
	entryAlt0     color.RGBA // Topology entry group alternating tint A
	entryAlt1     color.RGBA // Topology entry group alternating tint B

	rule         color.RGBA // Subtle horizontal/vertical row divider
	border       color.RGBA // Card / tag / panel border
	borderStrong color.RGBA // Chart baseline / emphasized divider

	ink          color.RGBA // Primary typography
	inkSecondary color.RGBA // Secondary typography
	muted        color.RGBA // Muted column labels & metadata
	subtle       color.RGBA // Footer / watermark / weak indices

	accent    color.RGBA // Brand accent
	speedDown color.RGBA // Download bandwidth series
	speedUp   color.RGBA // Upload bandwidth series

	success    color.RGBA // Success / full unlock / low latency / 0% loss
	partial    color.RGBA // Partial unlock (Originals) / moderate latency / partial loss
	restricted color.RGBA // Region restricted / high latency
	rateLimit  color.RGBA // Rate-limited / challenge / unknown risk control
	failure    color.RGBA // Failure / timeout / severe loss

	badgeSuccess     badgeColors
	badgePartial     badgeColors
	badgeRestricted  badgeColors
	badgeRateLimited badgeColors
	badgeTimeout     badgeColors
	badgeFailure     badgeColors
	badgeInfo        badgeColors
	badgeIndigo      badgeColors
	badgeEntry       badgeColors
	badgeNeutral     badgeColors

	calloutErrorBg     color.RGBA
	calloutErrorBorder color.RGBA
	calloutErrorInk    color.RGBA
	calloutErrorTitle  color.RGBA

	flagBorder color.RGBA
}

func paletteFor(theme string) reportPalette {
	if strings.EqualFold(strings.TrimSpace(theme), model.ReportThemeDark) {
		return darkPalette()
	}
	return lightPalette()
}

func lightPalette() reportPalette {
	return reportPalette{
		dark: false,

		paper:         color.RGBA{0xf8, 0xfa, 0xfc, 0xff}, // #F8FAFC
		surface:       color.RGBA{0xff, 0xff, 0xff, 0xff}, // #FFFFFF
		surfaceSubtle: color.RGBA{0xf1, 0xf5, 0xf9, 0xff}, // #F1F5F9
		rowStripe:     color.RGBA{0xfa, 0xfb, 0xfd, 0xff}, // #FAFBFD
		plotBg:        color.RGBA{0xf8, 0xfa, 0xfc, 0xff}, // #F8FAFC
		entryAlt0:     color.RGBA{0xf8, 0xfa, 0xfc, 0xff}, // #F8FAFC
		entryAlt1:     color.RGBA{0xf1, 0xf5, 0xf9, 0xff}, // #F1F5F9

		rule:         color.RGBA{0xed, 0xf2, 0xf7, 0xff}, // #EDF2F7
		border:       color.RGBA{0xe2, 0xe8, 0xf0, 0xff}, // #E2E8F0
		borderStrong: color.RGBA{0xcb, 0xd5, 0xe1, 0xff}, // #CBD5E1

		ink:          color.RGBA{0x0f, 0x17, 0x2a, 0xff}, // #0F172A
		inkSecondary: color.RGBA{0x47, 0x55, 0x69, 0xff}, // #475569
		muted:        color.RGBA{0x64, 0x74, 0x8b, 0xff}, // #64748B
		subtle:       color.RGBA{0x94, 0xa3, 0xb8, 0xff}, // #94A3B8

		accent:    color.RGBA{0x25, 0x63, 0xeb, 0xff}, // #2563EB
		speedDown: color.RGBA{0x02, 0x84, 0xc7, 0xff}, // #0284C7
		speedUp:   color.RGBA{0x4f, 0x46, 0xe5, 0xff}, // #4F46E5

		success:    color.RGBA{0x05, 0x96, 0x69, 0xff}, // #059669
		partial:    color.RGBA{0xb4, 0x53, 0x09, 0xff}, // #B45309
		restricted: color.RGBA{0xc2, 0x41, 0x0c, 0xff}, // #C2410C
		rateLimit:  color.RGBA{0x33, 0x4e, 0x68, 0xff}, // #334E68
		failure:    color.RGBA{0xdc, 0x26, 0x26, 0xff}, // #DC2626

		badgeSuccess: badgeColors{
			bg:     color.RGBA{0xec, 0xfd, 0xf5, 0xff}, // #ECFDF5
			border: color.RGBA{0xa7, 0xf3, 0xd0, 0xff}, // #A7F3D0
			fg:     color.RGBA{0x04, 0x78, 0x57, 0xff}, // #047857
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0xff, 0xfb, 0xeb, 0xff}, // #FFFBEB
			border: color.RGBA{0xfd, 0xe6, 0x8a, 0xff}, // #FDE68A
			fg:     color.RGBA{0xb4, 0x53, 0x09, 0xff}, // #B45309
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0xff, 0xf7, 0xed, 0xff}, // #FFF7ED
			border: color.RGBA{0xfe, 0xd7, 0xaa, 0xff}, // #FED7AA
			fg:     color.RGBA{0xc2, 0x41, 0x0c, 0xff}, // #C2410C
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0xf0, 0xf5, 0xfa, 0xff}, // #F0F5FA (blue-slate)
			border: color.RGBA{0xc7, 0xd6, 0xe6, 0xff}, // #C7D6E6
			fg:     color.RGBA{0x33, 0x4e, 0x68, 0xff}, // #334E68
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0xff, 0xf1, 0xf2, 0xff}, // #FFF1F2
			border: color.RGBA{0xfe, 0xcd, 0xd3, 0xff}, // #FECDD3
			fg:     color.RGBA{0xbe, 0x12, 0x3c, 0xff}, // #BE123C
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0xfe, 0xf2, 0xf2, 0xff}, // #FEF2F2
			border: color.RGBA{0xfe, 0xca, 0xca, 0xff}, // #FECACA
			fg:     color.RGBA{0xb9, 0x1c, 0x1c, 0xff}, // #B91C1C
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0xf0, 0xf9, 0xff, 0xff}, // #F0F9FF
			border: color.RGBA{0xba, 0xe6, 0xfd, 0xff}, // #BAE6FD
			fg:     color.RGBA{0x03, 0x69, 0xa1, 0xff}, // #0369A1
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0xee, 0xf2, 0xff, 0xff}, // #EEF2FF
			border: color.RGBA{0xc7, 0xd2, 0xfe, 0xff}, // #C7D2FE
			fg:     color.RGBA{0x43, 0x38, 0xca, 0xff}, // #4338CA
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0xef, 0xf6, 0xff, 0xff}, // #EFF6FF
			border: color.RGBA{0xbf, 0xdb, 0xfe, 0xff}, // #BFDBFE
			fg:     color.RGBA{0x1d, 0x4e, 0xd8, 0xff}, // #1D4ED8
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0xf1, 0xf5, 0xf9, 0xff}, // #F1F5F9
			border: color.RGBA{0xe2, 0xe8, 0xf0, 0xff}, // #E2E8F0
			fg:     color.RGBA{0x64, 0x74, 0x8b, 0xff}, // #64748B
		},

		calloutErrorBg:     color.RGBA{0xfe, 0xf2, 0xf2, 0xff},
		calloutErrorBorder: color.RGBA{0xfe, 0xca, 0xca, 0xff},
		calloutErrorInk:    color.RGBA{0x99, 0x1b, 0x1b, 0xff},
		calloutErrorTitle:  color.RGBA{0xb9, 0x1c, 0x1c, 0xff},

		flagBorder: color.RGBA{0x0f, 0x17, 0x2a, 36},
	}
}

func darkPalette() reportPalette {
	return reportPalette{
		dark: true,

		paper:         color.RGBA{0x0b, 0x11, 0x20, 0xff}, // #0B1120
		surface:       color.RGBA{0x11, 0x18, 0x27, 0xff}, // #111827
		surfaceSubtle: color.RGBA{0x1e, 0x29, 0x3b, 0xff}, // #1E293B
		rowStripe:     color.RGBA{0x15, 0x1f, 0x32, 0xff}, // #151F32
		plotBg:        color.RGBA{0x0d, 0x15, 0x26, 0xff}, // #0D1526
		entryAlt0:     color.RGBA{0x13, 0x1c, 0x2e, 0xff}, // #131C2E
		entryAlt1:     color.RGBA{0x1a, 0x25, 0x38, 0xff}, // #1A2538

		rule:         color.RGBA{0x1f, 0x2d, 0x42, 0xff}, // #1F2D42
		border:       color.RGBA{0x29, 0x37, 0x4d, 0xff}, // #29374D
		borderStrong: color.RGBA{0x47, 0x55, 0x69, 0xff}, // #475569

		ink:          color.RGBA{0xf1, 0xf5, 0xf9, 0xff}, // #F1F5F9
		inkSecondary: color.RGBA{0xcb, 0xd5, 0xe1, 0xff}, // #CBD5E1
		muted:        color.RGBA{0x94, 0xa3, 0xb8, 0xff}, // #94A3B8
		subtle:       color.RGBA{0x64, 0x74, 0x8b, 0xff}, // #64748B

		accent:    color.RGBA{0x60, 0xa5, 0xfa, 0xff}, // #60A5FA
		speedDown: color.RGBA{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8
		speedUp:   color.RGBA{0x81, 0x8c, 0xf8, 0xff}, // #818CF8

		success:    color.RGBA{0x34, 0xd3, 0x99, 0xff}, // #34D399
		partial:    color.RGBA{0xfb, 0xbf, 0x24, 0xff}, // #FBBF24
		restricted: color.RGBA{0xfb, 0x92, 0x3c, 0xff}, // #FB923C
		rateLimit:  color.RGBA{0x93, 0xc5, 0xfd, 0xff}, // #93C5FD
		failure:    color.RGBA{0xf8, 0x71, 0x71, 0xff}, // #F87171

		badgeSuccess: badgeColors{
			bg:     color.RGBA{0x06, 0x33, 0x27, 0xff},
			border: color.RGBA{0x0f, 0x5c, 0x45, 0xff},
			fg:     color.RGBA{0x6e, 0xe7, 0xb7, 0xff},
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0x3b, 0x26, 0x06, 0xff},
			border: color.RGBA{0x6b, 0x45, 0x0a, 0xff},
			fg:     color.RGBA{0xfc, 0xd3, 0x4d, 0xff},
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0x3d, 0x1c, 0x0b, 0xff},
			border: color.RGBA{0x73, 0x35, 0x14, 0xff},
			fg:     color.RGBA{0xfd, 0xba, 0x74, 0xff},
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0x1b, 0x28, 0x38, 0xff},
			border: color.RGBA{0x35, 0x4b, 0x65, 0xff},
			fg:     color.RGBA{0x93, 0xc5, 0xfd, 0xff},
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0x3b, 0x14, 0x20, 0xff},
			border: color.RGBA{0x6e, 0x24, 0x38, 0xff},
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0x3b, 0x12, 0x19, 0xff},
			border: color.RGBA{0x6e, 0x21, 0x2b, 0xff},
			fg:     color.RGBA{0xfc, 0xa5, 0xa5, 0xff},
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0x0c, 0x2d, 0x42, 0xff},
			border: color.RGBA{0x16, 0x4e, 0x6e, 0xff},
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff},
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0x1e, 0x1b, 0x4b, 0xff},
			border: color.RGBA{0x37, 0x30, 0xa3, 0xff},
			fg:     color.RGBA{0xa5, 0xb4, 0xfc, 0xff},
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0x17, 0x25, 0x54, 0xff},
			border: color.RGBA{0x1e, 0x40, 0xaf, 0xff},
			fg:     color.RGBA{0x93, 0xc5, 0xfd, 0xff},
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0x1e, 0x29, 0x3b, 0xff},
			border: color.RGBA{0x33, 0x41, 0x55, 0xff},
			fg:     color.RGBA{0x94, 0xa3, 0xb8, 0xff},
		},

		calloutErrorBg:     color.RGBA{0x2c, 0x12, 0x19, 0xff},
		calloutErrorBorder: color.RGBA{0x6e, 0x21, 0x2b, 0xff},
		calloutErrorInk:    color.RGBA{0xfc, 0xa5, 0xa5, 0xff},
		calloutErrorTitle:  color.RGBA{0xf8, 0x71, 0x71, 0xff},

		flagBorder: color.RGBA{0xff, 0xff, 0xff, 48},
	}
}

func (p reportPalette) statePill(state model.TaskState) pillColors {
	switch state {
	case model.TaskCompleted:
		return pillColors{
			bg:     p.badgeSuccess.bg,
			border: p.badgeSuccess.border,
			fg:     p.badgeSuccess.fg,
			dot:    p.success,
		}
	case model.TaskFailed:
		return pillColors{
			bg:     p.badgeFailure.bg,
			border: p.badgeFailure.border,
			fg:     p.badgeFailure.fg,
			dot:    p.failure,
		}
	case model.TaskPartial:
		dot := p.partial
		if !p.dark {
			dot = color.RGBA{0xd9, 0x77, 0x06, 0xff}
		}
		return pillColors{
			bg:     p.badgePartial.bg,
			border: p.badgePartial.border,
			fg:     p.badgePartial.fg,
			dot:    dot,
		}
	default:
		return pillColors{
			bg:     p.surfaceSubtle,
			border: p.borderStrong,
			fg:     p.inkSecondary,
			dot:    p.muted,
		}
	}
}

func (p reportPalette) lossTone(pct float64) color.RGBA {
	switch {
	case pct >= 50:
		return p.failure
	case pct > 0:
		return p.partial
	default:
		return p.success
	}
}

func (p reportPalette) latencyTone(ms float64) color.RGBA {
	switch {
	case ms < 200:
		return p.success
	case ms < 500:
		return p.partial
	default:
		return p.restricted
	}
}

func (p reportPalette) rateTone(pct float64) color.RGBA {
	switch {
	case pct >= 80:
		return p.success
	case pct >= 50:
		return p.partial
	default:
		return p.failure
	}
}

func (p reportPalette) metricTone(s model.MeasurementStatus) color.RGBA {
	switch s {
	case model.StatusSuccess:
		return p.success
	case model.StatusFailed, model.StatusTimeout:
		return p.failure
	case model.StatusPartial:
		return p.partial
	case model.StatusRestricted:
		return p.restricted
	case model.StatusUnknown:
		return p.rateLimit
	default:
		return p.muted
	}
}

// metricBadge maps semantic metrics (including unlock levels, latency, packet
// loss, IP risk and bandwidth) into high-contrast theme-aware badge colors.
func (p reportPalette) metricBadge(m model.MetricView) (bg, border, fg color.RGBA) {
	if strings.HasPrefix(m.ItemID, "service.") {
		bc := p.serviceBadge(m)
		return bc.bg, bc.border, bc.fg
	}
	switch m.Status {
	case model.StatusTimeout:
		return p.badgeTimeout.bg, p.badgeTimeout.border, p.badgeTimeout.fg
	case model.StatusFailed:
		return p.badgeFailure.bg, p.badgeFailure.border, p.badgeFailure.fg
	case model.StatusRestricted:
		return p.badgeRestricted.bg, p.badgeRestricted.border, p.badgeRestricted.fg
	case model.StatusPartial:
		return p.badgePartial.bg, p.badgePartial.border, p.badgePartial.fg
	case model.StatusUnknown:
		return p.badgeRateLimited.bg, p.badgeRateLimited.border, p.badgeRateLimited.fg
	case model.StatusSuccess:
		if m.Unit == model.UnitMillisecond && m.HasValue {
			switch {
			case m.Value < 200:
				return p.badgeSuccess.bg, p.badgeSuccess.border, p.badgeSuccess.fg
			case m.Value < 500:
				return p.badgePartial.bg, p.badgePartial.border, p.badgePartial.fg
			default:
				return p.badgeRestricted.bg, p.badgeRestricted.border, p.badgeRestricted.fg
			}
		}
		if m.ItemID == "latency.loss" && m.HasValue {
			switch p.lossTone(m.Value) {
			case p.failure:
				return p.badgeFailure.bg, p.badgeFailure.border, p.badgeFailure.fg
			case p.partial:
				return p.badgePartial.bg, p.badgePartial.border, p.badgePartial.fg
			default:
				return p.badgeSuccess.bg, p.badgeSuccess.border, p.badgeSuccess.fg
			}
		}
		if m.ItemID == "network.ip_risk" {
			return p.badgeIndigo.bg, p.badgeIndigo.border, p.badgeIndigo.fg
		}
		if m.Unit == model.UnitMegabit && m.HasValue {
			return p.badgeInfo.bg, p.badgeInfo.border, p.badgeInfo.fg
		}
		return p.badgeSuccess.bg, p.badgeSuccess.border, p.badgeSuccess.fg
	default:
		return p.badgeNeutral.bg, p.badgeNeutral.border, p.badgeNeutral.fg
	}
}

func (p reportPalette) serviceBadge(m model.MetricView) badgeColors {
	level := strings.ToLower(strings.TrimSpace(m.UnlockLevel))
	if level == "" {
		switch m.Status {
		case model.StatusSuccess:
			level = model.UnlockFull
		case model.StatusPartial:
			level = model.UnlockPartial
		case model.StatusRestricted:
			level = model.UnlockRestricted
		case model.StatusTimeout:
			level = model.UnlockTimeout
		case model.StatusFailed:
			level = model.UnlockFailed
		case model.StatusUnsupported, model.StatusSkipped:
			level = model.UnlockUnsupported
		default:
			hint := m.Summary + " " + m.Reason + " " + m.Text
			switch {
			case strings.Contains(hint, "限流"):
				level = model.UnlockRateLimited
			case strings.Contains(hint, "验证") || strings.Contains(hint, "风控") || strings.Contains(hint, "登录") || strings.Contains(hint, "密钥"):
				level = model.UnlockChallenge
			default:
				level = model.UnlockUnknown
			}
		}
	}
	switch level {
	case model.UnlockFull:
		return p.badgeSuccess
	case model.UnlockPartial:
		return p.badgePartial
	case model.UnlockRestricted:
		return p.badgeRestricted
	case model.UnlockRateLimited, model.UnlockChallenge:
		return p.badgeRateLimited
	case model.UnlockTimeout:
		return p.badgeTimeout
	case model.UnlockFailed:
		return p.badgeFailure
	case model.UnlockUnsupported:
		return p.badgeNeutral
	default:
		return p.badgeRateLimited
	}
}
