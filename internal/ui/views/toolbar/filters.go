package toolbar

import (
	"slices"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server/platform"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func unifiedGlassBar(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	h := float32(36)
	gap := float32(6)
	padH := float32(6)
	if compact {
		h, gap, padH = 32, 4, 4
	}
	ui.Row(c.Key("unified-glass-bar")).Grow(1).MinWidth(0).Height(h).Padding(0, padH).Radius(999).
		AlignItems(ui.Center).Gap(gap).
		Material(glass.Glass{Tint: p.GlassTint}).
		Border(1, p.GlassBorder).
		InsetShadow(0, 1, 0, 0, p.CardInsetHi).
		Shadow(0, 6, 22, 0, p.CardShadow).
		Children(func() {
			FormatSegments(a, c, t, p)
			ui.Box(c).Size(1, 14).Shrink(0).Background(p.HairlineStrong)

			if a.SystemPhotos.Active {
				ui.Box(c).Grow(1)
			} else {
				contentSearch(a, c, t, p)
			}

			ui.Box(c).Size(1, 14).Shrink(0).Background(p.HairlineStrong)

			// Compact optical zoom slider
			sliderW := float32(52)
			if compact {
				sliderW = 40
			}
			ui.Row(c).AlignItems(ui.Center).Gap(5).Padding(0, 4).Shrink(0).Tooltip("调整缩略图尺寸").Children(func() {
				ui.Icon(c, icons.ImageSize).FontSize(13).TextColor(t.TextMuted)
				ui.Slider(c, &a.TileWidth, 130, 280).Width(sliderW).Label("缩略图大小").
					OnChange(func() {
						if a.Gallery.Drag != nil {
							if a.Gallery.Drag.Moved {
								a.RestoreSelection(a.Gallery.Drag.Base)
							}
							a.Gallery.Drag = nil
						}
					})
			})
		})
}

func contentSearch(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	placeholder := "按画面描述搜索，如雪山日出、徒步剪影"
	if !a.Search.HasModel() {
		placeholder = "在左下角设置模型后按画面搜索…"
	}
	ui.SearchField(c.Key("content"), &a.Search.Draft).Bind(&a.Search.Field).
		Placeholder(placeholder).Label("描述照片").
		Background(ui.Transparent).Border(0, ui.Transparent).
		MinWidth(70).Grow(1).
		OnChange(a.SearchDraftChanged).OnSubmit(a.SubmitContentSearch)

	inlineSearchChip(a, c, t, p)
}

func FormatSegments(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	type option struct {
		kind  int
		label string
	}
	options := []option{{state.AllPhotos, "全部"}, {state.RawPhotos, "RAW"}, {state.JPEGPhotos, "JPEG"}, {state.OtherPhotos, "其他"}}
	if a.SystemPhotos.Active {
		options = []option{{state.AllPhotos, "全部"}, {state.OtherPhotos, "照片"}}
	}
	if platform.SupportsNativeMedia {
		options = append(options, option{state.Videos, "视频"})
	}
	selected := max(0, slices.IndexFunc(options, func(o option) bool { return o.kind == a.Kind }))
	const width = 42
	const inset = 2
	parts := ui.SegmentedBase(c, &selected, len(options))
	parts.Track.Padding(inset).Radius(999).Background(p.SegmentTrackBg).
		Label("媒体格式").Shrink(0).OnChange(func() {
		a.Kind = options[selected].kind
		a.ApplyFilters()
	}).Children(func() {
		highlight := ui.Box(c.Key("highlight")).Absolute().Top(inset).Bottom(inset).Width(width).
			Radius(999).
			Material(glass.Glass{Style: glass.Clear, Tint: p.SegmentPillTint}).
			Border(1, p.SegmentPillBdr).
			InsetShadow(0, 1, 0, 0, p.SegmentPillHi).
			Shadow(0, 2, 7, 0, p.SegmentPillShd).
			ZIndex(-1).PassThrough().
			Transition(theme.SwitchMotion)

		anyPressed := false
		for i, option := range options {
			label := option.label
			segment := parts.Segment(i).Width(width).Padding(3.5, 0).Center().Label(label)
			if segment.Pressed() {
				anyPressed = true
			}
			textCol := t.TextMuted
			weight := 500
			if i == selected {
				textCol = t.Text
				if p.Dark {
					textCol = p.GlassText
				}
				weight = 600
			} else if segment.Hovered() {
				textCol = t.Text
			}
			segment.Children(func() {
				txt := ui.Text(c, label).FontSize(11.5).FontWeight(weight).SingleLine()
				txt.TextColor(txt.AnimateColor("col", textCol, theme.TextColorEase))
			})
		}

		lastIdx := ui.Local(parts.Track, "last-idx", func() int { return selected })
		switchRun := ui.Local(parts.Track, "switch-run", func() uint64 { return 0 })
		if *lastIdx != selected {
			*lastIdx = selected
			*switchRun++
		}
		highlight.Left(float32(selected*width + inset))
		if *switchRun > 0 {
			sx := highlight.Keyframes("glide", []ui.Keyframe{
				{Value: 1},
				{At: 95 * time.Millisecond, Value: 1.07, Ease: ui.EaseOut},
				{At: 260 * time.Millisecond, Value: 1, Ease: ui.EaseInOut},
			}, ui.KeyframeOptions{Run: *switchRun})
			sy := 1 + (sx-1)*0.45
			highlight.Scale(sx, sy)
		}
		pose := ui.Pose{}
		if anyPressed {
			pose = ui.Pose{Scale: 1.04}
		}
		highlight.AnimatePose(pose, ui.Snappy)
	})
}
