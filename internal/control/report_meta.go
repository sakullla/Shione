package control

import (
	"context"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

func isDownloadMeasurement(m model.Measurement) bool {
	return m.ItemID == engine.ItemDownload || m.Kind == model.MetricDownload
}

func isUploadMeasurement(m model.Measurement) bool {
	return m.ItemID == engine.ItemUpload || m.Kind == model.MetricUpload
}

func isBandwidthMeasurement(m model.Measurement) bool {
	return isDownloadMeasurement(m) || isUploadMeasurement(m)
}

func isLatencyMeasurement(m model.Measurement) bool {
	return m.Kind == model.MetricLatency ||
		m.ItemID == engine.ItemTCPPing ||
		m.ItemID == engine.ItemHTTP ||
		m.ItemID == engine.ItemPacketLoss
}

func formatBackendVersion(b Backend) string {
	if v := strings.TrimSpace(b.Version); v != "" {
		return netinfo.Mask(v)
	}
	name := strings.TrimSpace(b.Kernel.Name)
	core := strings.TrimSpace(b.Kernel.CoreVersion)
	mod := strings.TrimSpace(b.Kernel.ModuleVersion)
	switch {
	case name != "" && core != "":
		return netinfo.Mask(name + " " + core)
	case core != "":
		return netinfo.Mask(core)
	case name != "" && mod != "":
		return netinfo.Mask(name + " " + mod)
	case mod != "":
		return netinfo.Mask(mod)
	case name != "":
		return netinfo.Mask(name)
	default:
		return ""
	}
}

func (c *Controller) backendVersions(ctx context.Context, ids []string) map[string]string {
	if len(ids) == 0 {
		return nil
	}
	var out map[string]string
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		b, err := c.store.loadBackend(id)
		if err != nil {
			continue
		}
		ver := formatBackendVersion(b)
		if ver == "" {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(ids))
		}
		out[id] = ver
	}
	return out
}

func estimateSampleBytes(m model.Measurement) int64 {
	if m.Status != model.StatusSuccess || len(m.Samples) == 0 {
		return 0
	}
	if m.Unit != "" && m.Unit != model.UnitMegabit {
		return 0
	}
	var total float64
	var prevOffset float64
	for i, s := range m.Samples {
		if s.Value <= 0 || math.IsNaN(s.Value) || math.IsInf(s.Value, 0) {
			if s.Offset > 0 {
				prevOffset = s.Offset.Seconds()
			}
			continue
		}
		dt := 1.0
		if s.Offset > 0 {
			off := s.Offset.Seconds()
			if i == 0 {
				dt = off
			} else if off > prevOffset {
				dt = off - prevOffset
			}
			prevOffset = off
		}
		if dt <= 0 || dt > 10 {
			dt = 1.0
		}
		// 1 Mbps = 125,000 bytes/sec
		total += s.Value * 125000.0 * dt
	}
	if total <= 0 {
		return 0
	}
	return int64(math.Round(total))
}

func (c *Controller) taskTrafficBytes(ctx context.Context, taskID string, measurements []model.Measurement) int64 {
	var usageBytes int64
	if err := c.store.reader().QueryRowContext(
		ctx,
		"SELECT coalesce(sum(up + down), 0) FROM attempt_usage WHERE task_id = ?",
		taskID,
	).Scan(&usageBytes); err == nil && usageBytes > 0 {
		return usageBytes
	}

	var fallback int64
	for _, m := range measurements {
		if m.PayloadBytes > 0 {
			fallback += m.PayloadBytes
			continue
		}
		if !isBandwidthMeasurement(m) {
			continue
		}
		if m.Stats != nil && m.Stats.Total > 0 {
			fallback += int64(math.Round(m.Stats.Total))
			continue
		}
		fallback += estimateSampleBytes(m)
	}
	return fallback
}

func summarizeTaskFilter(f model.Filter) string {
	if f.Empty() {
		return ""
	}
	var parts []string
	cleanTerms := func(list []string) []string {
		out := make([]string, 0, len(list))
		for _, item := range list {
			if t := strings.TrimSpace(item); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	if inc := cleanTerms(f.Include); len(inc) > 0 {
		parts = append(parts, "+"+strings.Join(inc, ","))
	}
	if re := strings.TrimSpace(f.IncludeRegex); re != "" {
		parts = append(parts, "+/"+re+"/")
	}
	if exc := cleanTerms(f.Exclude); len(exc) > 0 {
		parts = append(parts, "-"+strings.Join(exc, ","))
	}
	if re := strings.TrimSpace(f.ExcludeRegex); re != "" {
		parts = append(parts, "-/"+re+"/")
	}
	if protos := cleanTerms(f.Protocols); len(protos) > 0 {
		parts = append(parts, "proto:"+strings.Join(protos, ","))
	}
	if len(parts) == 0 {
		return ""
	}
	summary := netinfo.Mask(strings.Join(parts, " "))
	const maxRunes = 80
	if utf8.RuneCountInString(summary) > maxRunes {
		runes := []rune(summary)
		summary = string(runes[:maxRunes-1]) + "…"
	}
	return summary
}

// populateResultMeta fills result.Meta from persisted task metadata, backend
// versions, attempt_usage / measurement traffic totals, effective threads,
// ping sample count, filter summary and sort order.
func (c *Controller) populateResultMeta(ctx context.Context, rec *taskRecord, result *TaskResult) {
	if rec == nil || result == nil {
		return
	}
	meta := &model.ReportMeta{
		AppVersion:      strings.TrimSpace(buildinfo.Version),
		BackendVersions: c.backendVersions(ctx, rec.Task.Backends),
		FilterSummary:   summarizeTaskFilter(rec.Task.Filter),
	}

	if sortBy := strings.ToLower(strings.TrimSpace(rec.Params.SortBy)); sortBy != "" && model.ValidSortBy(sortBy) {
		meta.SortBy = sortBy
	}

	start := rec.Task.Progress.StartedAt
	end := rec.Task.UpdatedAt
	if start != nil && !start.IsZero() && !end.IsZero() && !end.Before(*start) {
		meta.ElapsedSeconds = end.Sub(*start).Seconds()
		meta.HasElapsed = true
	} else if !rec.Task.CreatedAt.IsZero() && !end.IsZero() && end.After(rec.Task.CreatedAt) {
		meta.ElapsedSeconds = end.Sub(rec.Task.CreatedAt).Seconds()
		meta.HasElapsed = true
	}

	meta.TotalTrafficBytes = c.taskTrafficBytes(ctx, rec.Task.ID, result.Measurements)

	hasDownload := slices.Contains(rec.Task.Selection.Selected, engine.ItemDownload)
	hasUpload := slices.Contains(rec.Task.Selection.Selected, engine.ItemUpload)
	hasLatency := slices.Contains(rec.Task.Selection.Selected, engine.ItemTCPPing) ||
		slices.Contains(rec.Task.Selection.Selected, engine.ItemHTTP) ||
		slices.Contains(rec.Task.Selection.Selected, engine.ItemPacketLoss)

	var obsDLThreads, obsULThreads, obsPingCount int
	for _, m := range result.Measurements {
		if isDownloadMeasurement(m) {
			hasDownload = true
			if m.Threads > obsDLThreads {
				obsDLThreads = m.Threads
			}
		} else if isUploadMeasurement(m) {
			hasUpload = true
			if m.Threads > obsULThreads {
				obsULThreads = m.Threads
			}
		}
		if isLatencyMeasurement(m) {
			hasLatency = true
			if m.Stats != nil && m.Stats.Count > obsPingCount {
				obsPingCount = m.Stats.Count
			} else if len(m.Samples) > obsPingCount {
				obsPingCount = len(m.Samples)
			}
		}
	}

	if hasDownload {
		switch {
		case obsDLThreads > 0:
			meta.DownloadThreads = obsDLThreads
		default:
			for _, fs := range result.BackendSpeed {
				if fs.DownloadThreads > meta.DownloadThreads {
					meta.DownloadThreads = fs.DownloadThreads
				}
			}
			if meta.DownloadThreads == 0 && rec.Params.DownloadThreads > 0 {
				meta.DownloadThreads = rec.Params.DownloadThreads
			}
		}
	}
	if hasUpload {
		switch {
		case obsULThreads > 0:
			meta.UploadThreads = obsULThreads
		default:
			for _, fs := range result.BackendSpeed {
				if fs.UploadThreads > meta.UploadThreads {
					meta.UploadThreads = fs.UploadThreads
				}
			}
			if meta.UploadThreads == 0 && rec.Params.UploadThreads > 0 {
				meta.UploadThreads = rec.Params.UploadThreads
			}
		}
	}
	if hasLatency {
		if obsPingCount > 0 {
			meta.PingCount = obsPingCount
		} else if rec.Params.LatencySamples > 0 {
			meta.PingCount = rec.Params.LatencySamples
		}
	}

	if !meta.IsEmpty() {
		result.Meta = meta
	}
}
