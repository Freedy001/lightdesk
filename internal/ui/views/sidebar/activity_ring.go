package sidebar

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

type ringGlyph int

const (
	ringGlyphNone ringGlyph = iota
	ringGlyphPause
	ringGlyphAlert
)

type ringSpec struct {
	frac          float64
	indeterminate bool
	pulse         bool
	glyph         ringGlyph
	color         ui.Color
}

func activeRingSpecs(a *state.Browser, t *ui.Theme, p theme.Palette, modelPhase state.ModelIndexPhase, background []state.BackgroundIndex) []ringSpec {
	s := &a.Search
	var rings []ringSpec
	if a.ScanActive() {
		rings = append(rings, ringSpec{
			frac:          a.ScanFraction(),
			indeterminate: a.Progress.Total <= 0,
			color:         p.Cobalt,
		})
	}
	if spec, ok := modelIndexRingSpec(s, t, p, modelPhase); ok {
		rings = append(rings, spec)
	} else if len(background) > 0 {
		var done, total int
		var running, indeterminate bool
		for _, job := range background {
			done += job.Status.Ready + job.Status.Failed
			total += job.Status.Total
			running = running || !job.Paused
			indeterminate = indeterminate || (!job.Paused && job.Status.Total == 0)
		}
		spec := ringSpec{color: p.Emerald, indeterminate: indeterminate}
		if total > 0 {
			spec.frac = float64(done) / float64(total)
		}
		if !running {
			spec.color, spec.glyph = p.Amber, ringGlyphPause
		}
		rings = append(rings, spec)
	}
	if s.DownloadingAny() {
		rings = append(rings, ringSpec{
			frac:          s.DownloadRingFraction(),
			indeterminate: s.DownloadRingIndeterminate(),
			color:         p.Violet,
		})
	}
	if spec, ok := syncRingSpec(a, t, p); ok {
		rings = append(rings, spec)
	}
	return rings
}

func syncRingSpec(a *state.Browser, t *ui.Theme, p theme.Palette) (ringSpec, bool) {
	snap := a.Sync.Snapshot
	switch snap.Phase {
	case ldsync.PhaseSyncing:
		return ringSpec{
			frac:          snap.Fraction(),
			indeterminate: snap.TotalFiles == 0 && snap.BytesTotal == 0,
			color:         p.Cobalt,
		}, true
	case ldsync.PhasePaused:
		frac := snap.Fraction()
		if frac <= 0 {
			frac = 1
		}
		return ringSpec{
			frac:  frac,
			glyph: ringGlyphPause,
			color: p.Amber,
		}, true
	case ldsync.PhaseConflict:
		return ringSpec{
			frac:  1,
			pulse: true,
			glyph: ringGlyphAlert,
			color: p.Amber,
		}, true
	case ldsync.PhaseError:
		return ringSpec{
			frac:  1,
			glyph: ringGlyphAlert,
			color: t.Danger,
		}, true
	default:
		return ringSpec{}, false
	}
}

func modelIndexRingSpec(s *state.PhotoSearch, t *ui.Theme, p theme.Palette, phase state.ModelIndexPhase) (ringSpec, bool) {
	switch phase {
	case state.ModelIndexRunning:
		return ringSpec{
			frac:          s.ModelIndexFraction(),
			indeterminate: s.Index.Total <= 0,
			color:         p.Emerald,
		}, true
	case state.ModelIndexPausedMemory:
		return ringSpec{
			frac:  s.ModelIndexFraction(),
			pulse: true,
			glyph: ringGlyphPause,
			color: p.Amber,
		}, true
	case state.ModelIndexPausedUser:
		return ringSpec{
			frac:  s.ModelIndexFraction(),
			glyph: ringGlyphPause,
			color: p.Amber,
		}, true
	case state.ModelIndexOffline:
		return ringSpec{
			frac:  s.ModelIndexFraction(),
			glyph: ringGlyphAlert,
			color: p.Amber,
		}, true
	case state.ModelIndexError:
		frac := s.ModelIndexFraction()
		if s.Index.Total <= 0 {
			frac = 1
		}
		return ringSpec{
			frac:  frac,
			glyph: ringGlyphAlert,
			color: t.Danger,
		}, true
	case state.ModelIndexCompleteWithFailed:
		return ringSpec{
			frac:  1,
			glyph: ringGlyphAlert,
			color: p.Amber,
		}, true
	default:
		return ringSpec{}, false
	}
}

func indexIndicatorTooltip(a *state.Browser, phase state.ModelIndexPhase, backgroundCount int) string {
	s := &a.Search
	var parts []string
	if a.ScanActive() {
		parts = append(parts, a.ScanProgressText())
	}
	switch phase {
	case state.ModelIndexRunning:
		parts = append(parts, "内容建库中 · "+s.ModelIndexProgressText())
	case state.ModelIndexPausedMemory:
		parts = append(parts, fmt.Sprintf("系统内存紧张，建库已自动暂停（%d / %d），内存恢复后自动继续", s.Index.Ready, s.Index.Total))
	case state.ModelIndexPausedUser:
		parts = append(parts, fmt.Sprintf("建库已暂停（%d / %d），点击查看或继续", s.Index.Ready, s.Index.Total))
	case state.ModelIndexOffline:
		parts = append(parts, "照片来源已断开，建库已暂停")
	case state.ModelIndexError:
		if s.IndexErr != "" {
			parts = append(parts, "内容建库中断："+s.IndexErr)
		} else {
			parts = append(parts, "内容建库中断，点击查看详情")
		}
	case state.ModelIndexCompleteWithFailed:
		parts = append(parts, fmt.Sprintf("内容索引已处理完成 · %d 张就绪，%d 张失败（点击重试）", s.Index.Ready, s.Index.Failed))
	case state.ModelIndexComplete:
		parts = append(parts, fmt.Sprintf("内容索引已完成 · 共 %d 张照片可按画面搜索（点击查看详情）", s.Index.Ready))
	case state.ModelIndexUnindexed:
		parts = append(parts, fmt.Sprintf("%d 张照片尚未建立内容索引（点击查看详情）", s.Index.Total))
	}
	if backgroundCount > 0 {
		parts = append(parts, fmt.Sprintf("%d 个来源有后台索引任务", backgroundCount))
	}
	if s.DownloadingAny() {
		parts = append(parts, s.DownloadSummary())
	}
	if syncTip := syncIndicatorTooltip(a); syncTip != "" {
		parts = append(parts, syncTip)
	}
	if len(parts) == 0 {
		return "查看扫描、建库与云盘同步进度"
	}
	return strings.Join(parts, " · ")
}

func syncIndicatorTooltip(a *state.Browser) string {
	snap := a.Sync.Snapshot
	switch snap.Phase {
	case ldsync.PhaseSyncing:
		if snap.CurrentFile != "" {
			return fmt.Sprintf("Google Drive 同步中 %d%% · %s", int(snap.Fraction()*100), snap.CurrentFile)
		}
		return fmt.Sprintf("Google Drive 同步中 %d%%", int(snap.Fraction()*100))
	case ldsync.PhasePaused:
		return "Google Drive 同步已暂停，点击查看或继续"
	case ldsync.PhaseConflict:
		return fmt.Sprintf("Google Drive 存在 %d 项同步冲突，点击前往处理", len(snap.Conflicts))
	case ldsync.PhaseError:
		if snap.LastError != "" {
			return "Google Drive 同步异常：" + snap.LastError
		}
		return "Google Drive 同步异常，点击查看详情"
	default:
		if a.SyncConnected() && a.SyncEnabledPairCount() > 0 {
			return fmt.Sprintf("Google Drive 已就绪 · %d 对目录已绑定", a.SyncEnabledPairCount())
		}
		return ""
	}
}

func drawConcentricRings(painter *ui.Painter, r ui.Rect, trackCol ui.Color, rings []ringSpec, reduceMotion bool) {
	if len(rings) == 0 {
		return
	}
	cx := r.X + r.W/2
	cy := r.Y + r.H/2

	var radii []float32
	var strokeW float32
	switch len(rings) {
	case 1:
		radii = []float32{12.6}
		strokeW = 2.7
	case 2:
		radii = []float32{13.6, 9.0}
		strokeW = 2.5
	default:
		radii = []float32{14.4, 10.3, 6.2}
		strokeW = 2.3
	}

	nowMs := painter.Now().UnixMilli()
	nowPhase := float32(nowMs%1800) / 1800.0
	for i, ring := range rings {
		if i >= len(radii) {
			break
		}
		if (ring.indeterminate || ring.pulse) && !reduceMotion {
			painter.AnimationFrame()
		}
		fg := ring.color
		if ring.pulse && !reduceMotion {
			fg = pulseColor(fg, nowMs)
		}
		drawSingleRing(painter, cx, cy, radii[i], strokeW, trackCol, fg, ring.frac, ring.indeterminate, nowPhase)
	}
	if len(rings) == 1 && rings[0].glyph != ringGlyphNone {
		fg := rings[0].color
		if rings[0].pulse && !reduceMotion {
			fg = pulseColor(fg, nowMs)
		}
		drawRingGlyph(painter, cx, cy, radii[0], rings[0].glyph, fg)
	}
}

func pulseColor(col ui.Color, nowMs int64) ui.Color {
	phase := float64(nowMs%2200) / 2200.0
	factor := float32(0.72 + 0.28*math.Cos(phase*2*math.Pi))
	return col.Alpha((float32(col.A) / 255.0) * factor)
}

func drawRingGlyph(painter *ui.Painter, cx, cy, radius float32, glyph ringGlyph, col ui.Color) {
	scale := radius / 12.6
	switch glyph {
	case ringGlyphPause:
		barW := 2.1 * scale
		barH := 7.4 * scale
		gap := 2.5 * scale
		painter.Fill(ui.Rect{X: cx - gap/2 - barW, Y: cy - barH/2, W: barW, H: barH}, col, barW/2)
		painter.Fill(ui.Rect{X: cx + gap/2, Y: cy - barH/2, W: barW, H: barH}, col, barW/2)
	case ringGlyphAlert:
		stemW := 2.0 * scale
		stemH := 5.2 * scale
		dotR := 1.15 * scale
		painter.Fill(ui.Rect{X: cx - stemW/2, Y: cy - 4.2*scale, W: stemW, H: stemH}, col, stemW/2)
		painter.Fill(ui.Rect{X: cx - dotR, Y: cy + 2.3*scale, W: 2 * dotR, H: 2 * dotR}, col, dotR)
	}
}

func drawSingleRing(painter *ui.Painter, cx, cy, radius, strokeW float32, trackCol, fgCol ui.Color, frac float64, indeterminate bool, phase float32) {
	track := new(ui.Path).Circle(cx, cy, radius)
	painter.StrokePath(track, strokeW, trackCol)

	if indeterminate {
		start := phase
		end := start + 0.30
		painter.Transform(ui.Rotation(-90), cx, cy, func() {
			if end <= 1 {
				arc := new(ui.Path).Circle(cx, cy, radius).Trim(start, end).Cap(ui.RoundCap)
				painter.StrokePath(arc, strokeW, fgCol)
			} else {
				arc1 := new(ui.Path).Circle(cx, cy, radius).Trim(start, 1).Cap(ui.RoundCap)
				arc2 := new(ui.Path).Circle(cx, cy, radius).Trim(0, end-1).Cap(ui.RoundCap)
				painter.StrokePath(arc1, strokeW, fgCol)
				painter.StrokePath(arc2, strokeW, fgCol)
			}
		})
		return
	}
	sweep := float32(min(1, max(0.05, frac)))
	painter.Transform(ui.Rotation(-90), cx, cy, func() {
		arc := new(ui.Path).Circle(cx, cy, radius).Trim(0, sweep).Cap(ui.RoundCap)
		painter.StrokePath(arc, strokeW, fgCol)
	})
}
