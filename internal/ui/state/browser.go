package state

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/platform"
	"lightdesk/internal/library"
	"lightdesk/internal/ui/copyqueue"
	"lightdesk/internal/ui/theme"
	"lightdesk/internal/ui/thumbnails"
	"lightdesk/internal/ui/usersettings"
)

const (
	AppName  = "Lightdesk"
	AppTitle = AppName + "（光桌）"

	DefaultSource = "/Volumes/Untitled"
	CopyTask      = "复制照片"
)

const (
	AllPhotos = iota
	RawPhotos
	NonRawPhotos
	Videos
)

const (
	DatesTab = iota
	FoldersTab
)

// DateGroup aggregates the photo count for a single capture date.
type DateGroup struct {
	Date  string
	Count int
}

// GalleryState stores the layout preference, viewport, and active marquee drag.
type GalleryState struct {
	CompactSquares   bool
	layoutFile       string
	Scroll, Dates    ui.ScrollState
	Width, Height    float32
	OriginX, OriginY float32
	DisplayScale     float32
	LastScrollY      float32
	ScrollDir        int
	Drag             *Marquee
}

// DragStackCard stores one photo in the macOS Photos-style fanned drag stack
// and its initial offset from the pointer when gathering began.
type DragStackCard struct {
	PhotoID  string
	FromDX   float32
	FromDY   float32
	FanDX    float32
	FanDY    float32
	FanAngle float32
	Alpha    float32
}

// Marquee tracks an active rubber-band selection drag or hold-to-gather photo drag on the photo grid.
type Marquee struct {
	Start, Pointer    ui.Point
	WinPointer        ui.Point
	Base              map[int]uint64
	Mods              ui.Modifiers
	At                int
	Moved             bool
	StartedOnSelected bool
	DoubleClick       bool
	Transferring      bool
	PressTime         time.Time
	GatherAt          time.Time
	Stack             []DragStackCard
	LastScroll        time.Time
}

// PreviewState holds the lightbox dialog state, zoom/pan viewport, LRU cache,
// and image loading coordination.
type PreviewState struct {
	Open          bool
	Photo         int
	At            int
	Dir           int
	Image         *ui.Bitmap
	Placeholder   *ui.Bitmap
	Failed        bool
	Error         string
	CloudProgress float64
	VideoPrepared bool
	VideoReady    bool
	VideoView     *platform.VideoView
	VideoPlaying  bool
	VideoTime     float64
	VideoDuration float64
	VideoMuted    bool
	videoStart    func()
	LoadedSide    int
	HiResLoading  bool

	Pure          bool
	MetaOpen      bool
	FilmstripOpen bool
	ToastText     string
	ToastUntil    time.Time

	Zoom         float32
	PanX, PanY   float32
	Panning      bool
	StageW       float32
	StageH       float32
	TopInset     float32
	BottomInset  float32
	SideInset    float32
	InsetsSet    bool
	DisplayScale float32

	panStartX, panStartY float32
	panOrigX, panOrigY   float32

	cancel         context.CancelFunc
	hiresCancel    context.CancelFunc
	prefetchCancel context.CancelFunc
	detailsCancel  context.CancelFunc
	slot           chan struct{}
	prefetchSlot   chan struct{}
	cache          map[string]previewCacheItem
	prefetching    map[string]bool
	details        map[string]library.PhotoDetails
	detailsLoading map[string]bool
	cacheClock     uint64
}

type previewCacheItem struct {
	bitmap  *ui.Bitmap
	maxSide int
	used    uint64
}

// Browser holds the shared application state across all UI modules.
type Browser struct {
	Ctx    context.Context
	Lib    *library.Library
	Window *mygo.Window
	Update func(func())
	Jobs   sync.WaitGroup

	Root       string
	Photos     []library.Photo
	Dates      []DateGroup
	dateCounts map[string]int
	TotalBytes int64
	History    usersettings.SourceHistory
	Warnings   []string
	Exiftool   bool
	Status     string

	SystemPhotos   SystemPhotosState
	Search         PhotoSearch
	Settings       SettingsSheetState
	Cull           CullState
	Sync           SyncState
	localWatch     localWatchState
	SidebarTab     int
	Folders        *FolderNavigation
	SelectedDates  map[string]bool
	dateAnchor     string
	Kind           int
	Order          string
	TileWidth      float64
	Filtered       []int
	filterScratch  []int
	ScanWaiting    []library.Photo
	ScanTotal      int
	Selected       map[int]uint64
	selectionSeq   uint64
	SelectedBytes  int64
	Cursor, Anchor int
	Gallery        GalleryState

	Picking        bool
	Task           string
	Progress       library.Progress
	cancel         context.CancelFunc
	Stopping       bool
	fileOpsPending int

	CopyQueue    *copyqueue.Queue
	Destination  string
	CopyFailures int

	NewFolderOpen     bool
	NewFolderParent   string
	NewFolderName     string
	NewFolderErr      string
	FolderRenameField ui.Handle

	UndoHistory UndoManager

	Preview PreviewState

	Theme      theme.Mode
	themeFile  string
	Thumbnails thumbnails.Cache
}

// New initializes a Browser bound to lib.
func New(ctx context.Context, lib *library.Library) *Browser {
	return &Browser{
		Ctx:       ctx,
		Lib:       lib,
		Search:    newPhotoSearch(lib),
		Cull:      newCullState(),
		Sync:      newSyncState(),
		Exiftool:  library.Exiftool() != "",
		TileWidth: 190,
		Order:     "最新优先",
		Folders:   NewFolderNavigation("", nil),
		Selected:  make(map[int]uint64),
		Cursor:    -1,
		Anchor:    -1,
		Preview: PreviewState{
			Zoom:         1,
			slot:         make(chan struct{}, 2),
			prefetchSlot: make(chan struct{}, 1),
			cache:        make(map[string]previewCacheItem),
			prefetching:  make(map[string]bool),
		},
	}
}
