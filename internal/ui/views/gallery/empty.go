package gallery

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func Empty(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, topInset float32) {
	folder := a.ActiveFolder()
	root := ui.Column(c).Absolute().Fill().Padding(topInset, 24, state.GalleryBottomInset, 24).Center()
	galleryContextMenu(a, c, root)
	root.Children(func() {
		card := ui.Column(c).Width(420).Padding(28, 32).Center().Gap(14).Radius(24).
			Material(glass.Glass{Tint: p.GlassTint, Clarity: 0.25}).
			Border(1, p.CardBorder).
			Shadow(0, 12, 36, 0, p.CardShadow)
		card.Children(func() {
			if label := loadingLabel(a); label != "" {
				icons.LoadingLogo(c, 56, label)
				ui.Text(c, label).FontSize(18).FontWeight(600)
				return
			}
			icons.Logo(c, 56)
			switch {
			case a.SystemPhotos.Active && a.SystemPhotos.Error != "":
				ui.Text(c, "无法打开系统照片图库").FontSize(18).FontWeight(600)
				ui.Text(c, a.SystemPhotos.Error).FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
				ui.Button(c, "重试").OnClick(a.RetrySystemPhotos)
			case !a.SystemPhotos.Active && a.Root == "":
				ui.Text(c, "打开相机或照片文件夹").FontSize(19).FontWeight(600)
				ui.Text(c, "连接 A7C 时，请将 USB 连接模式设为「海量存储器」。").
					FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
				cta := ui.ButtonBase(c).Padding(9, 18).Radius(999).AlignItems(ui.Center).Gap(7).
					Cursor(ui.CursorPointer).Disabled(a.Picking).Label("打开照片文件夹").
					Material(glass.Glass{Tint: p.GlassAccent, Interactive: !a.Picking}).
					Shadow(0, 6, 18, 0, t.Accent.Alpha(0.32)).
					OnClick(func() { a.PickFolder(true, nil) })
				cta.Children(func() {
					ui.Icon(c, icons.Folder).FontSize(14).TextColor(p.GlassText)
					ui.Text(c, "打开照片文件夹").FontSize(13).FontWeight(600).TextColor(p.GlassText).SingleLine()
				})
			case a.Search.Offline && (a.Search.Submitted != "" || a.Search.SimilarPhoto != nil):
				ui.Text(c, "照片来源已断开").FontSize(18).FontWeight(600)
			case a.Search.SimilarPhoto != nil:
				switch a.Search.Phase {
				case state.SearchError:
					ui.Text(c, "相似图片查找未完成").FontSize(18).FontWeight(600)
					if a.Search.QueryErr != "" {
						ui.Text(c, a.Search.QueryErr).FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
					}
				default:
					ui.Text(c, "没有找到相似照片").FontSize(18).FontWeight(600)
					ui.Text(c, "点击顶部搜索栏中的 × 返回照片列表。").FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
				}
			case a.Search.Submitted != "":
				switch a.Search.Phase {
				case state.SearchEmpty, state.SearchComplete:
					ui.Text(c, "当前筛选下没有已建库照片").FontSize(18).FontWeight(600)
				case state.SearchError:
					ui.Text(c, "内容搜索未完成").FontSize(18).FontWeight(600)
				default:
					ui.Text(c, "输入描述并搜索").FontSize(18).FontWeight(600)
				}
			case a.SystemPhotos.Active:
				ui.Text(c, "没有符合条件的照片或视频").FontSize(18).FontWeight(600)
			case len(a.Photos) == 0 || folder != "" && a.Folders.Counts[folder] == 0:
				ui.Text(c, "这个文件夹中没有照片").FontSize(18).FontWeight(600)
				if folder != "" {
					ui.Text(c, "支持从外部拖入照片，或按 ⌘V / 右键粘贴图片到此文件夹。").
						FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
				} else {
					ui.Text(c, "支持 JPEG、PNG、GIF、WebP、BMP、TIFF、HEIC、ARW 和 DNG。").
						FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
				}
			default:
				ui.Text(c, "没有符合条件的照片").FontSize(18).FontWeight(600)
				ui.Text(c, "试试其他日期、文件类型或调整照片描述。").FontSize(12.5).TextColor(t.TextMuted)
			}
		})
	})
}

func loadingLabel(a *state.Browser) string {
	switch {
	case a.Task == "扫描照片":
		return "正在读取照片…"
	case a.SystemPhotos.Active && a.SystemPhotos.Loading:
		return "正在读取系统照片图库…"
	case !a.SystemPhotos.Active && a.Root != "" && !a.Search.Offline &&
		a.Search.SimilarPhoto != nil && a.Search.Phase == state.SearchRecalling:
		return "正在查找相似图片…"
	case !a.Search.Offline && a.Search.Submitted != "" && a.Search.Phase == state.SearchRecalling:
		return "正在查找照片…"
	default:
		return ""
	}
}
