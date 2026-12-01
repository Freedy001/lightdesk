package sidebar

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server/platform"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

type ringSpec struct {
	frac          float64
	indeterminate bool
	color         ui.Color
}

func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, vibrant bool) {
	bar := c.TitleBar()
	topPad := max(bar.Bottom+8, 16)

	side := ui.Column(c).Width(state.SidebarWidth).Shrink(0).FillHeight().
		Padding(topPad, 0, 0, 0)
	if !vibrant {
		side.Background(p.SidebarBg)
	}
	side.Children(func() {
		// Brand header + draggable window title region
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(9).Padding(2, 14, 10, 14).DragWindow().Children(func() {
			ui.Box(c).Size(24, 24).Radius(7).Center().Shrink(0).
				LinearGradient(ui.LinearGradient{
					Angle: 145,
					Stops: []ui.GradientStop{
						{Color: p.BrandStart, At: 0},
						{Color: p.BrandEnd, At: 1},
					},
				}).
				InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.22)).
				Shadow(0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.16)).
				Children(func() {
					ui.Icon(c, icons.Aperture).FontSize(13.5).TextColor(ui.Hex("#FFFFFF"))
				})
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, state.AppName).FontSize(13).FontWeight(650).SingleLine()
				ui.Text(c, "光桌照片库").FontSize(10.5).TextColor(t.TextMuted).SingleLine()
			})
		})

		// Quiet source selector + quick action pair
		name, path := "选择相机或文件夹", "打开本地文件夹或相机磁盘"
		if a.Root != "" {
			name, path = filepath.Base(a.Root), a.Root
		}
		if a.SystemPhotos.Active {
			name, path = state.SystemPhotosName, "Apple「照片」"
		}
		ui.Column(c).FillWidth().Padding(0, 11, 11, 11).Gap(7).Children(func() {
			pickBtn := ui.ButtonBase(c).FillWidth().Padding(6.5, 9).Radius(8).
				AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("选择照片来源").
				Disabled(a.Task != "" || a.Picking).Tooltip(path)
			pickBg := p.SidebarCardBg
			if pickBtn.Hovered() && a.Task == "" && !a.Picking {
				pickBg = p.CardHoverBg
			}
			pickBtn.Background(pickBg).Border(1, p.Hairline).
				Transition(theme.ColorEase).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, name).FontSize(12.5).FontWeight(600).SingleLine().TruncateMiddle()
					ui.Text(c, path).FontSize(10).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
				})
				ui.Icon(c, icons.ChevronUpDown).FontSize(12.5).TextColor(t.TextMuted)
			})
			pickBtn.PopoverMenuButton(func(m *ui.Menu) {
				m.MaxWidth(520)
				if m.Item("选择新目录…").Chosen() {
					a.PickFolder(true, nil)
				}
				if platform.SupportsNativeMedia && m.Item(state.SystemPhotosName).Checked(a.SystemPhotos.Active).Chosen() {
					a.OpenSystemPhotos()
				}
				if len(a.History.Paths) > 0 {
					m.Separator()
				}
				for _, recent := range a.History.Paths {
					if m.Item(recent).Checked(recent == a.Root).Chosen() {
						a.Scan(recent)
					}
				}
			})

			ui.Row(c).FillWidth().Gap(6).Children(func() {
				chipButton(c, p, icons.Camera, "连接 A7C", state.DefaultSource, false, a.Task != "" || a.Picking, func() {
					a.Scan(state.DefaultSource)
				}).Grow(1)
				chipButton(c, p, icons.Refresh, "重新扫描", "重新扫描当前照片来源", a.Task == "扫描照片" || a.SystemPhotos.Loading, a.Task != "" || a.Picking || a.SystemPhotos.Loading, func() {
					if a.SystemPhotos.Active {
						a.RetrySystemPhotos()
					} else {
						a.Scan(a.Root)
					}
				}).Grow(1)
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(p.Hairline)

		// Library navigation
		ui.Column(c).FillWidth().Padding(9, 10, 5, 10).Gap(7).Children(func() {
			if a.SystemPhotos.Active {
				systemAlbums(a, c, t, p)
				dateButton(a, c, t, p, "", "所有日期", len(a.Photos))
				return
			}
			dateButton(a, c, t, p, "", "全部照片", max(a.ScanTotal, len(a.Photos)))
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Padding(0, 2).Children(func() {
				Tabs(a, c, t)
				if a.SidebarTab == state.DatesTab {
					label := fmt.Sprintf("%d 天", len(a.Dates))
					if n := len(a.SelectedDates); n > 1 {
						label = fmt.Sprintf("已选 %d 天", n)
					}
					ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().TextAlign(ui.End).
						FontSize(10.5).TextColor(p.InkFaint).
						ContentTransition(ui.ContentTransition{Numeric: true})
				}
			})
		})

		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Padding(0, 10, 8, 10).Children(func() {
			if a.SidebarTab == state.FoldersTab {
				folderTree(a, c, t, p)
			} else {
				dateList(a, c, t, p)
			}
		})

		// Bottom-left Settings Bar & Concentric Activity Rings (Scan / Vector Index / Model Download)
		bottomSettingsBar(a, c, t, p)
	})
}

func bottomSettingsBar(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	s := &a.Search
	anyRing := a.AnyIndexRingActive()
	if !anyRing {
		s.IndexPopoverOpen = false
	}

	ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
	ui.Row(c).FillWidth().Padding(8, 10).Gap(6).AlignItems(ui.Center).Children(func() {
		// Settings button
		settingsBtn := ui.ButtonBase(c).Grow(1).MinWidth(0).Padding(7, 9).Radius(9).
			AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer).
			Label("设置").Tooltip("打开模型与环境设置").
			OnClick(func() {
				s.IndexPopoverOpen = false
				a.OpenSearchSettings()
			})
		bg := ui.Transparent
		if settingsBtn.Pressed() {
			bg = p.PillBg
		} else if settingsBtn.Hovered() {
			bg = p.SurfaceHover
		}
		settingsBtn.Background(bg).Transition(theme.ColorEase).Children(func() {
			ui.Icon(c, icons.Settings).FontSize(15).TextColor(p.InkSecondary)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "设置").FontSize(12.5).FontWeight(550).TextColor(t.Text).SingleLine()
				ui.Text(c, s.SidebarModelCaption()).FontSize(10.5).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
			})
			dotCol := p.Amber
			switch {
			case s.DownloadingAny():
				dotCol = p.Violet
			case s.LoadingModel:
				dotCol = p.Cobalt
			case s.SidebarModelReady():
				dotCol = p.Emerald
			}
			ui.Box(c).Size(6.5, 6.5).Radius(999).Shrink(0).Background(dotCol)
		})

		// Concentric Ring Progress Indicator:
		// Cobalt = Photo Scan, Emerald (Amber when paused) = Model Index, Violet = Model Download
		if anyRing {
			ringBtn := ui.ButtonBase(c).Size(38, 38).Radius(9).Center().Shrink(0).
				Cursor(ui.CursorPointer).Label("查看索引详情").Tooltip("查看扫描、建库与模型下载进度").
				OnClick(func() { s.IndexPopoverOpen = !s.IndexPopoverOpen })
			ringBg := ui.Transparent
			if s.IndexPopoverOpen || ringBtn.Pressed() {
				ringBg = p.PillBg
			} else if ringBtn.Hovered() {
				ringBg = p.SurfaceHover
			}

			var rings []ringSpec
			if a.ScanActive() {
				rings = append(rings, ringSpec{
					frac:          a.ScanFraction(),
					indeterminate: a.Progress.Total <= 0,
					color:         p.Cobalt,
				})
			}
			if s.ModelIndexActive() {
				col := p.Emerald
				if s.Paused {
					col = p.Amber
				}
				rings = append(rings, ringSpec{
					frac:          s.ModelIndexFraction(),
					indeterminate: s.Index.Total <= 0 && !s.Paused,
					color:         col,
				})
			}
			if s.DownloadingAny() {
				rings = append(rings, ringSpec{
					frac:          s.DownloadRingFraction(),
					indeterminate: s.DownloadRingIndeterminate(),
					color:         p.Violet,
				})
			}

			ringBtn.Background(ringBg).Transition(theme.ColorEase).
				Draw(func(painter *ui.Painter, r ui.Rect) {
					drawConcentricRings(painter, r, p.RingTrack, rings)
				})

			indexDetailsPopover(a, c, t, p, ringBtn)
		}
	})
}

func drawConcentricRings(painter *ui.Painter, r ui.Rect, trackCol ui.Color, rings []ringSpec) {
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

	nowPhase := float32(painter.Now().UnixMilli()%1800) / 1800.0
	for i, ring := range rings {
		if i >= len(radii) {
			break
		}
		if ring.indeterminate {
			painter.AnimationFrame()
		}
		drawSingleRing(painter, cx, cy, radii[i], strokeW, trackCol, ring.color, ring.frac, ring.indeterminate, nowPhase)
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

func indexDetailsPopover(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, anchor ui.Element) {
	s := &a.Search
	sheetTint := ui.RGBA(252, 252, 251, 0.92)
	if p.Dark {
		sheetTint = ui.RGBA(30, 30, 34, 0.92)
	}
	ui.PopoverBase(c, anchor, &s.IndexPopoverOpen, func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorTopLeft, ui.AnchorBottomLeft).Margin(0, 0, 8, 0).
			Width(312).Padding(14).Radius(14).
			Material(glass.Glass{Tint: sheetTint, Clarity: 0.08}).
			Border(1, p.GlassBorder).
			Shadow(0, 14, 36, 0, p.PreviewShadow).
			Label("索引进度")

		ui.Column(c).FillWidth().Gap(11).Children(func() {
			// Header
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "索引进度").FontSize(13).FontWeight(650).TextColor(t.Text).Grow(1).SingleLine()
				closeBtn := ui.ButtonBase(c).Size(24, 24).Radius(999).Center().Cursor(ui.CursorPointer).
					Label("关闭索引详情").OnClick(func() { s.IndexPopoverOpen = false })
				if closeBtn.Hovered() {
					closeBtn.Background(p.SurfaceHover)
				}
				closeBtn.Children(func() {
					ui.Icon(c, icons.Close).FontSize(12).TextColor(t.TextMuted)
				})
			})

			scanActive := a.ScanActive()
			modelActive := s.ModelIndexActive()
			dlKeys := s.ActiveDownloadKeys()
			shown := 0

			if scanActive {
				shown++
				pctText := "进行中"
				if a.Progress.Total > 0 {
					pctText = fmt.Sprintf("%d%%", int(a.ScanFraction()*100))
				}
				ringDetailRow(c, t, p, p.Cobalt, a.ScanFraction(), a.Progress.Total <= 0,
					"扫描照片", "外圈", pctText, a.ScanProgressText(), func() {
						popLinkButton(c, "取消扫描", t.TextMuted, a.Stopping, a.CancelTask)
					})
			}

			if modelActive {
				if shown > 0 {
					ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
				}
				shown++
				pct := int(s.ModelIndexFraction() * 100)
				pctText := fmt.Sprintf("%d%%", pct)
				accentCol := p.Emerald
				if s.Paused {
					pctText = fmt.Sprintf("已暂停 %d%%", pct)
					accentCol = p.Amber
				}
				ringTag := "内圈"
				if len(dlKeys) > 0 && scanActive {
					ringTag = "中圈"
				}
				ringDetailRow(c, t, p, accentCol, s.ModelIndexFraction(), s.Index.Total <= 0 && !s.Paused,
					"模型向量建库", ringTag, pctText, s.ModelIndexProgressText(), func() {
						if s.Index.Failed > 0 {
							popLinkButton(c, "重试失败", p.Amber, s.Indexing || s.Offline || s.Pressure != platform.MemoryNormal, a.RetrySearchIndex)
						}
						if s.Paused {
							popLinkButton(c, "继续", p.Emerald, s.Offline || s.Pressure != platform.MemoryNormal, a.StartSearchIndex)
						} else {
							popLinkButton(c, "暂停", p.InkSecondary, false, a.PauseSearchIndex)
						}
					})
			}

			for _, key := range dlKeys {
				if shown > 0 {
					ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
				}
				shown++
				dl := s.Downloads[key]
				indet := dl.BytesTotal <= 0 || dl.Stage == "verifying" || dl.Stage == "extracting"
				pctText := fmt.Sprintf("%d%%", int(dl.Fraction()*100))
				meta := s.DownloadItemLabel(key)
				switch dl.Stage {
				case "verifying":
					pctText = "校验中"
					meta += " · 校验权重"
				case "extracting":
					pctText = "解压中"
					meta += " · 解压运行时"
				default:
					if dl.BytesTotal <= 0 {
						pctText = "准备中"
					}
					if dl.SpeedBPS > 0 {
						meta += fmt.Sprintf(" · %.1f MB/s", dl.SpeedBPS/(1<<20))
					}
				}
				cancelKey := key
				ringDetailRow(c, t, p, p.Violet, dl.Fraction(), indet,
					"模型下载", "内圈", pctText, meta, func() {
						popLinkButton(c, "取消", t.TextMuted, false, func() {
							a.CancelSlotDownload(cancelKey)
						})
					})
			}

			ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "完成后自动隐藏圆环").FontSize(11).TextColor(t.TextMuted).Grow(1).SingleLine()
				popLinkButton(c, "打开模型设置", p.Cobalt, false, func() {
					s.IndexPopoverOpen = false
					a.OpenSearchSettings()
				})
			})
		})
	})
}

func ringDetailRow(c *ui.Context, t *ui.Theme, p theme.Palette, accent ui.Color, frac float64, indet bool,
	title, ringTag, pctText, metaText string, actions func()) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		// Mini circular ring per active task
		ui.Box(c).Size(26, 26).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
			nowPhase := float32(painter.Now().UnixMilli()%1800) / 1800.0
			if indet {
				painter.AnimationFrame()
			}
			drawSingleRing(painter, r.X+r.W/2, r.Y+r.H/2, 10.5, 2.5, p.RingTrack, accent, frac, indet, nowPhase)
		})

		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Text(c, title).FontSize(12).FontWeight(550).TextColor(t.Text).SingleLine()
				ui.Text(c, ringTag).FontSize(10.5).TextColor(p.InkFaint).SingleLine()
				ui.Box(c).Grow(1)
				ui.Text(c, pctText).FontSize(12).FontWeight(650).TextColor(accent).SingleLine()
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, metaText).FontSize(11).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
				if actions != nil {
					actions()
				}
			})
		})
	})
}

func popLinkButton(c *ui.Context, label string, col ui.Color, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Padding(2, 4).Radius(5).Cursor(ui.CursorPointer).Shrink(0).
		Disabled(disabled).Label(label).OnClick(onClick)
	fg := col
	if disabled {
		fg = col.Alpha(0.45)
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(550).TextColor(fg).SingleLine()
	})
}

func dateList(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Scroll(c.Key("dates")).Grow(1).MinHeight(0).FillWidth().Gap(2).TrackScroll(&a.Gallery.Dates).Children(func() {
		month := ""
		for _, group := range a.Dates {
			if len(group.Date) != len("2006-01-02") {
				dateButton(a, c, t, p, group.Date, group.Date, group.Count)
				continue
			}
			if m := group.Date[:7]; m != month {
				month = m
				ui.Text(c.Key(month), strings.Replace(month, "-", " 年 ", 1)+" 月").
					FontSize(10.5).FontWeight(550).TextColor(p.InkFaint).Padding(8, 8, 3, 8)
			}
			dateButton(a, c, t, p, group.Date, group.Date[5:], group.Count)
		}
	})
}

func chipButton(c *ui.Context, p theme.Palette, ic *ui.SVG, label, tip string, spin, disabled bool, onClick func()) ui.Element {
	btn := ui.ButtonBase(c).Padding(5.5, 6).Radius(7).AlignItems(ui.Center).Justify(ui.Center).Gap(5).
		Cursor(ui.CursorPointer).Disabled(disabled).Tooltip(tip).Label(label).
		OnClick(onClick)
	bg := ui.Transparent
	if btn.Hovered() && !disabled {
		bg = p.SurfaceHover
	}
	btn.Background(bg).Border(1, p.Hairline).Transition(theme.ColorEase)
	pose := ui.Pose{}
	if btn.Pressed() && !disabled {
		pose = ui.Pose{Scale: 0.97}
	}
	btn.AnimatePose(pose, ui.Snappy)
	btn.Children(func() {
		iconEl := ui.Icon(c, ic).FontSize(11.5).TextColor(p.InkSecondary)
		if spin {
			iconEl.Rotate(iconEl.Loop("spin", 900*time.Millisecond, ui.Linear) * 360)
		}
		ui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(p.InkSecondary).SingleLine()
	})
	return btn
}

func dateButton(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, date, label string, count int) {
	chosen := a.SelectedDates[date] || date == "" && !a.HasSidebarFilter()
	row := ui.Row(c.Key(date)).FillWidth().AlignItems(ui.Center).Gap(7).
		Padding(6, 9).Radius(8).Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Label(label).AccessSelected(chosen).Focusable()
	row.OnClick(func() {
		if date == "" && a.SidebarTab == state.FoldersTab {
			a.ClearFolderFilter()
		} else {
			a.SelectDate(date, row.ClickModifiers())
		}
	})
	if date != "" && !a.SystemPhotos.Active {
		row.ContextMenu(func(m *ui.Menu) {
			if a.SelectedDates[date] && len(a.SelectedDates) > 1 {
				if m.Item(fmt.Sprintf("导出所选 %d 个日期", len(a.SelectedDates))).Disabled(!a.CanQueueCopy()).Chosen() {
					a.ExportDates(a.SelectedDates)
				}
			}
			if m.Item("导出 " + date).Disabled(!a.CanQueueCopy()).Chosen() {
				a.ExportDates(map[string]bool{date: true})
			}
		})
	}
	bg := ui.Transparent
	textCol := p.InkSecondary
	if date == "" {
		textCol = t.Text
	}
	countText := p.InkFaint
	if chosen {
		bg = p.CobaltSoft
		textCol = p.Cobalt
		countText = p.Cobalt
	} else if row.Hovered() {
		bg = p.SurfaceHover
	}
	row.Background(bg).Transition(theme.ColorEase)

	row.Children(func() {
		if date == "" {
			icCol := t.TextMuted
			if chosen {
				icCol = p.Cobalt
			}
			ui.Icon(c, icons.Grid).FontSize(13).TextColor(icCol)
		}
		weight := 450
		if chosen || date == "" {
			weight = 600
		}
		ui.Text(c, label).Grow(1).FontSize(12.5).FontWeight(weight).TextColor(textCol).SingleLine()
		ui.Text(c, fmt.Sprint(count)).FontSize(11).FontWeight(500).TextColor(countText).
			ContentTransition(ui.ContentTransition{Numeric: true})
	})
}

func systemAlbums(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	btn := ui.ButtonBase(c).FillWidth().AlignItems(ui.Center).Gap(7).Padding(6, 9).Radius(8).
		Label("浏览相簿和收藏").Cursor(ui.CursorPointer).Disabled(a.SystemPhotos.Error != "").
		Background(p.SidebarCardBg).Border(1, p.Hairline)
	btn.Children(func() {
		ui.Icon(c, icons.Folder).FontSize(13).TextColor(t.TextMuted)
		label := "相簿 · " + a.SystemAlbumTitle()
		if a.SystemPhotos.Album == "" {
			label = "相簿与收藏"
		}
		ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().FontSize(12).FontWeight(550)
		ui.Icon(c, icons.ChevronUpDown).FontSize(12).TextColor(t.TextMuted)
	})
	btn.PopoverMenuButton(func(m *ui.Menu) {
		if m.Item("图库全部项目").Checked(a.SystemPhotos.Album == "").Chosen() {
			a.OpenSystemAlbum("")
		}
		for index, album := range a.SystemPhotos.Albums {
			if album.Favorite || index == 0 || a.SystemPhotos.Albums[index-1].Favorite {
				m.Separator()
			}
			if m.Item(album.Title).Checked(album.ID == a.SystemPhotos.Album).Chosen() {
				a.OpenSystemAlbum(album.ID)
			}
		}
	})
}
