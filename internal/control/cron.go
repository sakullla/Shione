package control

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronExpr is a parsed standard 5-field cron schedule (minute, hour,
// day-of-month, month, day-of-week) evaluated in time.Local.
type CronExpr struct {
	Raw         string
	minutes     [60]bool
	hours       [24]bool
	dom         [32]bool
	months      [13]bool
	dow         [7]bool
	domWildcard bool
	dowWildcard bool
}

var cronAliases = map[string]string{
	"@hourly":   "0 * * * *",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@weekly":   "0 0 * * 0",
	"@monthly":  "0 0 1 * *",
}

var cronMonthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var cronDOWNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

// ParseCron parses a standard 5-field cron expression or supported alias
// (@hourly, @daily, @midnight, @weekly, @monthly).
func ParseCron(raw string) (*CronExpr, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("cron expression is empty")
	}
	normalized := trimmed
	if strings.HasPrefix(normalized, "@") {
		alias, ok := cronAliases[strings.ToLower(normalized)]
		if !ok {
			return nil, fmt.Errorf("unsupported cron alias %q", trimmed)
		}
		normalized = alias
	}
	fields := strings.Fields(normalized)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have 5 fields (minute hour dom month dow), got %d", len(fields))
	}

	expr := &CronExpr{Raw: trimmed}
	if err := parseCronField(fields[0], 0, 59, nil, expr.minutes[:]); err != nil {
		return nil, fmt.Errorf("minute field %q: %w", fields[0], err)
	}
	if err := parseCronField(fields[1], 0, 23, nil, expr.hours[:]); err != nil {
		return nil, fmt.Errorf("hour field %q: %w", fields[1], err)
	}
	expr.domWildcard = fields[2] == "*" || fields[2] == "?"
	domField := fields[2]
	if domField == "?" {
		domField = "*"
	}
	if err := parseCronField(domField, 1, 31, nil, expr.dom[:]); err != nil {
		return nil, fmt.Errorf("day-of-month field %q: %w", fields[2], err)
	}
	if err := parseCronField(fields[3], 1, 12, cronMonthNames, expr.months[:]); err != nil {
		return nil, fmt.Errorf("month field %q: %w", fields[3], err)
	}
	expr.dowWildcard = fields[4] == "*" || fields[4] == "?"
	dowField := fields[4]
	if dowField == "?" {
		dowField = "*"
	}
	var dowBuf [8]bool
	if err := parseCronField(dowField, 0, 7, cronDOWNames, dowBuf[:]); err != nil {
		return nil, fmt.Errorf("day-of-week field %q: %w", fields[4], err)
	}
	for i := 0; i < 7; i++ {
		expr.dow[i] = dowBuf[i]
	}
	if dowBuf[7] {
		expr.dow[0] = true
	}
	return expr, nil
}

func parseCronField(field string, minVal, maxVal int, names map[string]int, out []bool) error {
	if field == "" {
		return fmt.Errorf("empty field")
	}
	parts := strings.Split(field, ",")
	anySet := false
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("empty list entry")
		}
		step := 1
		rangePart := part
		if strings.Contains(part, "/") {
			pieces := strings.Split(part, "/")
			if len(pieces) != 2 || pieces[0] == "" || pieces[1] == "" {
				return fmt.Errorf("invalid step syntax %q", part)
			}
			s, err := strconv.Atoi(pieces[1])
			if err != nil || s <= 0 {
				return fmt.Errorf("invalid step %q", pieces[1])
			}
			step = s
			rangePart = pieces[0]
		}

		var start, end int
		switch {
		case rangePart == "*":
			start, end = minVal, maxVal
		case strings.Contains(rangePart, "-"):
			bounds := strings.Split(rangePart, "-")
			if len(bounds) != 2 || bounds[0] == "" || bounds[1] == "" {
				return fmt.Errorf("invalid range %q", rangePart)
			}
			var err error
			start, err = parseCronAtom(bounds[0], minVal, maxVal, names)
			if err != nil {
				return err
			}
			end, err = parseCronAtom(bounds[1], minVal, maxVal, names)
			if err != nil {
				return err
			}
			if start > end {
				return fmt.Errorf("range start %d exceeds end %d", start, end)
			}
		default:
			v, err := parseCronAtom(rangePart, minVal, maxVal, names)
			if err != nil {
				return err
			}
			start = v
			if strings.Contains(part, "/") {
				end = maxVal
			} else {
				end = v
			}
		}

		for v := start; v <= end; v += step {
			out[v] = true
			anySet = true
		}
	}
	if !anySet {
		return fmt.Errorf("matches no values")
	}
	return nil
}

func parseCronAtom(raw string, minVal, maxVal int, names map[string]int) (int, error) {
	if names != nil {
		if v, ok := names[strings.ToLower(raw)]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid number %q", raw)
	}
	if v < minVal || v > maxVal {
		return 0, fmt.Errorf("value %d out of range [%d,%d]", v, minVal, maxVal)
	}
	return v, nil
}

func (c *CronExpr) matchDay(t time.Time) bool {
	domMatch := c.dom[t.Day()]
	dowMatch := c.dow[int(t.Weekday())]
	if !c.domWildcard && !c.dowWildcard {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// Next returns the earliest trigger time strictly after `after`, evaluated in
// time.Local.
func (c *CronExpr) Next(after time.Time) (time.Time, error) {
	if c == nil {
		return time.Time{}, fmt.Errorf("nil cron expression")
	}
	loc := time.Local
	base := after.In(loc)
	// Start at the next whole minute strictly after `after`.
	t := time.Date(base.Year(), base.Month(), base.Day(), base.Hour(), base.Minute(), 0, 0, loc).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)

	for !t.After(limit) {
		if !c.months[int(t.Month())] {
			// Advance to the 1st of the next month at 00:00.
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		if !c.matchDay(t) {
			// Advance to next calendar day at 00:00.
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
			continue
		}
		if !c.hours[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
			continue
		}
		if !c.minutes[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t, nil
	}
	return time.Time{}, fmt.Errorf("cron expression %q has no matching trigger within 5 years", c.Raw)
}

// NextN returns the next n trigger times strictly after `after`.
func (c *CronExpr) NextN(after time.Time, n int) ([]time.Time, error) {
	if n <= 0 {
		return nil, nil
	}
	out := make([]time.Time, 0, n)
	cursor := after
	for i := 0; i < n; i++ {
		next, err := c.Next(cursor)
		if err != nil {
			return nil, err
		}
		out = append(out, next)
		cursor = next
	}
	return out, nil
}

// MinInterval estimates the minimum spacing between consecutive triggers by
// scanning consecutive firings starting from `after`.
func (c *CronExpr) MinInterval(after time.Time, samples int) (time.Duration, error) {
	if samples < 2 {
		samples = 24
	}
	runs, err := c.NextN(after, samples)
	if err != nil {
		return 0, err
	}
	if len(runs) < 2 {
		return 0, nil
	}
	minGap := runs[1].Sub(runs[0])
	for i := 2; i < len(runs); i++ {
		if gap := runs[i].Sub(runs[i-1]); gap < minGap {
			minGap = gap
		}
	}
	return minGap, nil
}

// ValidateCronMinInterval parses a cron expression, verifies it produces at
// least 5 future trigger times, and enforces minIntervalMinutes (when > 0).
func ValidateCronMinInterval(expr string, minIntervalMinutes int, now time.Time) (*CronExpr, []time.Time, time.Duration, error) {
	parsed, err := ParseCron(expr)
	if err != nil {
		return nil, nil, 0, err
	}
	next5, err := parsed.NextN(now, 5)
	if err != nil {
		return nil, nil, 0, err
	}
	minGap, err := parsed.MinInterval(now, 48)
	if err != nil {
		return nil, nil, 0, err
	}
	if minIntervalMinutes > 0 {
		required := time.Duration(minIntervalMinutes) * time.Minute
		if minGap < required {
			return parsed, next5, minGap, fmt.Errorf("cron trigger interval (%d min) is shorter than minimum allowed (%d min)", int(minGap/time.Minute), minIntervalMinutes)
		}
	}
	return parsed, next5, minGap, nil
}
