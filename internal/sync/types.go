package sync

import (
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// SyncMode controls the direction of synchronization for a local <-> remote directory pair.
type SyncMode string

const (
	ModeMirror     SyncMode = "mirror"
	ModeUploadOnly SyncMode = "upload_only"
	ModePullOnly   SyncMode = "pull_only"
)

// Normalize ensures mode is a recognized SyncMode, defaulting to ModeMirror.
func (m SyncMode) Normalize() SyncMode {
	switch m {
	case ModeMirror, ModeUploadOnly, ModePullOnly:
		return m
	default:
		return ModeMirror
	}
}

// Label returns the Chinese UI label for a sync mode.
func (m SyncMode) Label() string {
	switch m {
	case ModeUploadOnly:
		return "仅上传备份"
	case ModePullOnly:
		return "仅从云端拉取"
	default:
		return "双向同步"
	}
}

// ProxyMode controls how the Google Drive HTTP client routes outbound traffic.
type ProxyMode string

const (
	ProxySystem ProxyMode = "system"
	ProxyCustom ProxyMode = "custom"
	ProxyDirect ProxyMode = "direct"
)

// Normalize ensures proxy mode is valid, defaulting to ProxySystem.
func (m ProxyMode) Normalize() ProxyMode {
	switch m {
	case ProxySystem, ProxyCustom, ProxyDirect:
		return m
	default:
		return ProxySystem
	}
}

// ProxyConfig configures HTTP/SOCKS5 proxy settings for Google Drive connections.
type ProxyConfig struct {
	Mode    ProxyMode `json:"mode"`
	Address string    `json:"address,omitempty"`
}

// AccountInfo describes the connected Google Drive account and quota.
type AccountInfo struct {
	Email        string `json:"email"`
	DisplayName  string `json:"displayName,omitempty"`
	QuotaLimit   int64  `json:"quotaLimit,omitempty"`
	QuotaUsed    int64  `json:"quotaUsed,omitempty"`
	Connected    bool   `json:"connected"`
	RootFolderID string `json:"rootFolderId,omitempty"`
}

// SyncPair binds one local album directory to one remote folder in Google Drive.
// Every enabled pair syncs all subdirectories and files completely (JPEG/HEIC/RAW/Video).
type SyncPair struct {
	ID             string   `json:"id"`
	LocalRoot      string   `json:"localRoot"`
	RemoteRootID   string   `json:"remoteRootId,omitempty"`
	RemoteRootName string   `json:"remoteRootName"`
	Mode           SyncMode `json:"mode"`
	Enabled        bool     `json:"enabled"`
}

// Config is persisted to sync-config.json in the Lightdesk user data directory.
type Config struct {
	DeviceID          string      `json:"deviceId"`
	DeviceName        string      `json:"deviceName"`
	OAuthClientID     string      `json:"oauthClientId,omitempty"`
	OAuthClientSecret string      `json:"oauthClientSecret,omitempty"`
	Account           AccountInfo `json:"account"`
	Pairs             []SyncPair  `json:"pairs"`
	SafeDelete        bool        `json:"safeDelete"`
	Proxy             ProxyConfig `json:"proxy"`
	UploadConcurrency int         `json:"uploadConcurrency"`
	ChunkSizeMB       int         `json:"chunkSizeMB"`
	PollIntervalSec   int         `json:"pollIntervalSec"`
}

// EntryState represents the persisted state of a tracked path in sync_entries.
type EntryState string

const (
	EntrySynced      EntryState = "synced"
	EntryPendingUp   EntryState = "pending_up"
	EntryPendingDown EntryState = "pending_down"
	EntryUploading   EntryState = "uploading"
	EntryDownloading EntryState = "downloading"
	EntryConflict    EntryState = "conflict"
	EntryError       EntryState = "error"
)

// FileSyncState is the UI-facing sync state for a photo file.
// Note: Gallery covers display ONLY unsynced / uploading / downloading (never synced or conflict).
type FileSyncState int

const (
	FileStateNone FileSyncState = iota
	FileStateSynced
	FileStateUnsynced
	FileStateUploading
	FileStateDownloading
	FileStateConflict
)

// SyncEntry is the three-way diff baseline row stored in sync_entries.
type SyncEntry struct {
	PairID          string
	RelPath         string // POSIX '/' separated + Unicode NFC
	IsDir           bool
	DriveFileID     string
	DriveParentID   string
	BaseSize        int64
	BaseMD5         string
	BaseLocalMtime  int64 // UnixNano
	BaseRemoteMtime int64 // UnixNano
	DriveRevision   string
	State           EntryState
	LastError       string
	UpdatedAt       int64 // UnixNano
}

// PairCursor stores per-pair remote change feed checkpoint metadata in sync_pairs.
type PairCursor struct {
	PairID         string
	AccountID      string
	LocalRoot      string
	RemoteRootID   string
	RemoteRootName string
	Mode           SyncMode
	ChangeToken    string
	LastSyncAt     int64 // Unix seconds
	Paused         bool
}

// TransferDirection identifies whether a resumable session is an upload or download.
type TransferDirection string

const (
	DirectionUpload   TransferDirection = "upload"
	DirectionDownload TransferDirection = "download"
)

// TransferSession records a resumable upload or download checkpoint in transfer_sessions.
type TransferSession struct {
	PairID      string
	RelPath     string
	Direction   TransferDirection
	SessionURI  string
	TempPath    string
	FileSize    int64
	FileMtime   int64 // UnixNano
	Offset      int64
	ExpectedMD5 string
	ExpiresAt   int64 // Unix seconds
}

// ConflictResolution specifies how a user resolves a two-sided edit conflict.
type ConflictResolution string

const (
	ResolveKeepBoth  ConflictResolution = "keep_both"
	ResolveUseLocal  ConflictResolution = "use_local"
	ResolveUseRemote ConflictResolution = "use_remote"
)

// ConflictItem describes a pending two-sided modification conflict stored in sync_conflicts.
type ConflictItem struct {
	ID           string `json:"id"`
	PairID       string `json:"pairId"`
	LocalRoot    string `json:"localRoot"`
	RelPath      string `json:"relPath"`
	DriveFileID  string `json:"driveFileId"`
	LocalSize    int64  `json:"localSize"`
	LocalMtime   int64  `json:"localMtime"` // UnixNano
	LocalMD5     string `json:"localMd5"`
	RemoteSize   int64  `json:"remoteSize"`
	RemoteMtime  int64  `json:"remoteMtime"` // UnixNano
	RemoteMD5    string `json:"remoteMd5"`
	RemoteDevice string `json:"remoteDevice,omitempty"`
	DetectedAt   int64  `json:"detectedAt"` // Unix seconds
}

// LocalPath returns the full native filesystem path of the conflicted local file.
func (c ConflictItem) LocalPath() string {
	return filepath.Join(c.LocalRoot, filepath.FromSlash(c.RelPath))
}

// RemoteItem represents a file or directory on the remote cloud provider.
type RemoteItem struct {
	ID           string
	ParentID     string
	Name         string
	RelPath      string // POSIX '/' separated + Unicode NFC relative to pair remote root
	IsDir        bool
	Size         int64
	MD5          string
	ModifiedTime time.Time
	CreatedTime  time.Time
	Revision     string
	Trashed      bool
	OriginDevice string
	Created      bool // Set when an ensure operation created the folder.
}

// RemoteChange represents an incremental change returned by the provider's changes feed.
type RemoteChange struct {
	FileID  string
	Removed bool
	Item    *RemoteItem // nil when Removed is true or inaccessible
}

// RemoteFolder represents a remote folder available for mapping under Lightdesk Photos.
type RemoteFolder struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	FullPath    string    `json:"fullPath"`
	CreatedTime time.Time `json:"createdTime,omitempty"`
	Created     bool      `json:"-"` // Set when an ensure operation created the folder.
}

// LocalFile describes a scanned file or directory on the local disk.
type LocalFile struct {
	RelPath string // POSIX '/' separated + Unicode NFC
	AbsPath string
	IsDir   bool
	Size    int64
	Mtime   int64 // UnixNano
	MD5     string
}

// SyncPhase is the high-level lifecycle state of the SyncEngine for UI indicators.
type SyncPhase int

const (
	PhaseDisabled SyncPhase = iota
	PhaseIdle
	PhaseSyncing
	PhasePaused
	PhaseConflict
	PhaseError
	PhaseOffline
)

// ManualSyncStage describes a Settings-triggered sync request.
type ManualSyncStage int

const (
	ManualSyncNone ManualSyncStage = iota
	ManualSyncPending
	ManualSyncRunning
)

// PairStatus summarizes runtime sync status for a single configured SyncPair.
type PairStatus struct {
	PairID        string
	LocalRoot     string
	RemoteName    string
	Mode          SyncMode
	Enabled       bool
	Syncing       bool
	LastSyncAt    time.Time
	LastError     string
	TotalFiles    int
	SyncedFiles   int
	PendingUp     int
	PendingDown   int
	ConflictCount int
}

// EngineSnapshot is an immutable UI-friendly snapshot emitted by SyncEngine on state changes.
type EngineSnapshot struct {
	Phase            SyncPhase
	ManualSync       ManualSyncStage
	Paused           bool
	ActiveUploads    int
	ActiveDownloads  int
	DoneFiles        int
	TotalFiles       int
	BytesDone        int64
	BytesTotal       int64
	SpeedBPS         float64
	CurrentFile      string
	CurrentDirection TransferDirection
	LastError        string
	LastSyncAt       time.Time
	Pairs            []PairStatus
	Conflicts        []ConflictItem
	// FileStates maps cleaned native absolute file path -> FileSyncState for fast gallery lookup.
	FileStates map[string]FileSyncState
}

// Fraction returns overall transfer progress in [0, 1].
func (s EngineSnapshot) Fraction() float64 {
	if s.BytesTotal > 0 {
		f := float64(s.BytesDone) / float64(s.BytesTotal)
		if f < 0 {
			return 0
		}
		if f > 1 {
			return 1
		}
		return f
	}
	if s.TotalFiles > 0 {
		f := float64(s.DoneFiles) / float64(s.TotalFiles)
		if f < 0 {
			return 0
		}
		if f > 1 {
			return 1
		}
		return f
	}
	return 0
}

// NormalizeRelPath converts a native or slash-separated relative path to clean POSIX NFC form.
func NormalizeRelPath(rel string) string {
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = norm.NFC.String(rel)
	rel = path.Clean(rel)
	rel = strings.TrimPrefix(rel, "./")
	rel = strings.TrimPrefix(rel, "/")
	if rel == "." {
		return ""
	}
	return rel
}

// ShouldIgnorePath reports whether a relative path or filename must be excluded from sync.
func ShouldIgnorePath(relPath string) bool {
	normPath := NormalizeRelPath(relPath)
	if normPath == "" {
		return true
	}
	segments := strings.Split(normPath, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return true
		}
		lower := strings.ToLower(seg)
		if lower == ".ds_store" || lower == "thumbs.db" || lower == "desktop.ini" {
			return true
		}
		if strings.HasPrefix(seg, ".") {
			return true
		}
		if strings.HasPrefix(seg, "._") || strings.HasPrefix(seg, ".lightdesk-tmp-") || strings.HasPrefix(seg, ".lightdesk-dl-") {
			return true
		}
		if strings.HasSuffix(lower, ".part") || strings.HasSuffix(lower, ".tmp") {
			return true
		}
	}
	return false
}

// ValidateCrossPlatformPath reports a human-readable error if any path segment is invalid on Windows/macOS/Linux.
func ValidateCrossPlatformPath(relPath string) string {
	normPath := NormalizeRelPath(relPath)
	if normPath == "" {
		return "路径为空"
	}
	const invalidChars = `<>:"|?*`
	for _, seg := range strings.Split(normPath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "包含非法路径段"
		}
		if strings.ContainsAny(seg, invalidChars) {
			return "文件名包含跨平台非法字符"
		}
		if strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return "文件名不能以空格或句点结尾"
		}
		for _, r := range seg {
			if r < 32 || unicode.IsControl(r) {
				return "文件名包含控制字符"
			}
		}
	}
	return ""
}
