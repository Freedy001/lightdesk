package state

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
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
	JPEGPhotos
	OtherPhotos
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

// GalleryState stores scroll, viewport measurement, and active marquee drag state.
type GalleryState struct {
	Scroll, Dates ui.ScrollState
	Width, Height float32
	Drag          *Marquee
}

// Marquee tracks an active rubber-band selection drag on the photo grid.
type Marquee struct {
	Start, Pointer ui.Point
	Base           map[int]uint64
	Mods           ui.Modifiers
	At             int
	Moved          bool
	LastScroll     time.Time
}

// PreviewState holds the lightbox dialog state and image loading coordination.
type PreviewState struct {
	Open   bool
	Photo  int
	At     int
	Dir    int
	Image  *ui.Bitmap
	Failed bool

	cancel context.CancelFunc
	slot   chan struct{}
}

// Browser holds the shared application state across all UI modules.
type Browser struct {
	Ctx    context.Context
	Lib    *server.Library
	Window *mygo.Window
	Update func(func())
	Jobs   sync.WaitGroup

	Root       string
	Photos     []server.Photo
	Dates      []DateGroup
	dateCounts map[string]int
	TotalBytes int64
	History    usersettings.SourceHistory
	Warnings   []string
	Exiftool   bool
	Status     string

	Query          string
	SidebarTab     int
	Folders        *FolderNavigation
	SelectedDates  map[string]bool
	dateAnchor     string
	Kind           int
	Order          string
	TileWidth      float64
	Filtered       []int
	filterScratch  []int
	ScanWaiting    []server.Photo
	ScanTotal      int
	Selected       map[int]uint64
	selectionSeq   uint64
	SelectedBytes  int64
	Cursor, Anchor int
	Gallery        GalleryState

	Picking  bool
	Task     string
	Progress server.Progress
	cancel   context.CancelFunc
	Stopping bool

	CopyQueue   *copyqueue.Queue
	ResultsOpen bool
	Destination string
	ByDate      bool
	CopyResult  string

	Preview PreviewState

	Theme      theme.Mode
	themeFile  string
	Thumbnails thumbnails.Cache
}

// New initializes a Browser bound to lib.
func New(ctx context.Context, lib *server.Library) *Browser {
	return &Browser{
		Ctx:       ctx,
		Lib:       lib,
		Exiftool:  server.Exiftool() != "",
		TileWidth: 190,
		Order:     "最新优先",
		ByDate:    true,
		Folders:   NewFolderNavigation("", nil),
		Selected:  make(map[int]uint64),
		Cursor:    -1,
		Anchor:    -1,
		Preview:   PreviewState{slot: make(chan struct{}, 1)},
	}
}
