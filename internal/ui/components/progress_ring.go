package components

import (
	"github.com/egoist/mygo/ui"
)

// ProgressRing draws a labeled ring for determinate or indeterminate progress.
func ProgressRing(c *ui.Context, trackCol, fgCol ui.Color, frac float64, indet bool, centerLabel string) {
	ui.Box(c).Size(52, 52).Center().Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx := r.X + r.W/2
		cy := r.Y + r.H/2
		const radius = float32(21)
		const strokeW = float32(3.4)

		track := new(ui.Path).Circle(cx, cy, radius)
		painter.StrokePath(track, strokeW, trackCol)

		if indet {
			painter.AnimationFrame()
			start := float32(painter.Now().UnixMilli()%1800) / 1800.0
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
		sweep := float32(min(1, max(0.04, frac)))
		painter.Transform(ui.Rotation(-90), cx, cy, func() {
			arc := new(ui.Path).Circle(cx, cy, radius).Trim(0, sweep).Cap(ui.RoundCap)
			painter.StrokePath(arc, strokeW, fgCol)
		})
	}).Children(func() {
		ui.Text(c, centerLabel).FontSize(11).FontWeight(650).TextColor(fgCol).SingleLine()
	})
}
