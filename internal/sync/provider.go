package sync

import (
	"context"
	"time"
)

// ProgressFunc reports transfer byte progress (done, total).
type ProgressFunc func(done, total int64)

// TransferBytesFunc reports new payload bytes transferred during this call, excluding resume offsets.
// Elapsed is the time taken to confirm an upload chunk, or zero for streamed download bytes.
type TransferBytesFunc func(bytes int64, elapsed time.Duration)

// SessionSaveFunc persists a resumable upload URI or download offset checkpoint.
type SessionSaveFunc func(session TransferSession) error

// UploadRequest carries metadata for uploading a local file to a remote provider.
type UploadRequest struct {
	PairID          string
	RelPath         string
	LocalPath       string
	ParentID        string
	ExistingID      string // non-empty to update existing remote file in place
	Name            string
	Size            int64
	ModTime         time.Time
	MD5             string
	OriginDevice    string
	ChunkSize       int64
	Resume          *TransferSession
	SaveSession     SessionSaveFunc
	OnProgress      ProgressFunc
	OnTransferBytes TransferBytesFunc
}

// DownloadRequest carries parameters for downloading a remote file atomically.
type DownloadRequest struct {
	PairID          string
	RelPath         string
	RemoteID        string
	DestPath        string
	ExpectedMD5     string
	Size            int64
	ModTime         time.Time
	Resume          *TransferSession
	SaveSession     SessionSaveFunc
	OnProgress      ProgressFunc
	OnTransferBytes TransferBytesFunc
}

// ChangesPage represents a page of remote changes plus the next saved page token.
type ChangesPage struct {
	Changes       []RemoteChange
	NextPageToken string
}

// DefaultRootFolderName is the default name for the application's cloud folder.
const DefaultRootFolderName = "Lightdesk Photos"

// ConfigurableProvider accepts changes to a provider's credentials and proxy.
type ConfigurableProvider interface {
	UpdateConfig(clientID, clientSecret string, proxy ProxyConfig)
}

// OAuthCredentialProvider resolves user settings against environment and built-in credentials.
type OAuthCredentialProvider interface {
	ResolveCredentials(clientID, clientSecret string) (string, string)
	HasDefaultCredentials() bool
}

// ProviderMetadata supplies the provider's default app folder name.
type ProviderMetadata interface {
	DefaultRootFolderName() string
}

// RemoteProvider abstracts cloud storage operations (Google Drive v3 first, extensible to S3/WebDAV).
type RemoteProvider interface {
	// Name returns the provider identifier (e.g. "gdrive").
	Name() string
	// IsAuthenticated reports whether valid OAuth credentials are available.
	IsAuthenticated() bool
	// Authenticate performs interactive login (e.g. OAuth 2.0 PKCE loopback) and returns account info.
	Authenticate(ctx context.Context) (AccountInfo, error)
	// SignOut clears stored credentials for this provider.
	SignOut(ctx context.Context) error
	// GetAccountInfo fetches current user email, display name, and storage quota.
	GetAccountInfo(ctx context.Context) (AccountInfo, error)
	// TestConnection verifies network/proxy connectivity to the provider endpoint.
	TestConnection(ctx context.Context) error

	// EnsureAppRoot finds or creates the top-level "Lightdesk Photos" folder in Drive.
	EnsureAppRoot(ctx context.Context) (RemoteFolder, error)
	// ListPairFolders lists existing subfolders under "Lightdesk Photos".
	ListPairFolders(ctx context.Context, appRootID string) ([]RemoteFolder, error)
	// EnsurePairFolder finds or creates a named folder under appRootID (merging duplicates).
	EnsurePairFolder(ctx context.Context, appRootID, name string) (RemoteFolder, error)

	// ListTree lists all non-trashed folders and files beneath rootID, resolving RelPath and deduplicating folders.
	ListTree(ctx context.Context, rootID string) ([]RemoteItem, error)
	// GetStartPageToken returns the initial token for incremental changes polling.
	GetStartPageToken(ctx context.Context) (string, error)
	// ListChanges fetches all incremental changes since pageToken.
	ListChanges(ctx context.Context, pageToken string) (ChangesPage, error)

	// EnsureFolder creates or finds a child folder under parentID, merging duplicates deterministically.
	EnsureFolder(ctx context.Context, parentID, name, originDevice, relHash string) (RemoteItem, error)
	// UploadFile uploads or updates a file using resumable chunked upload with MD5 verification.
	UploadFile(ctx context.Context, req UploadRequest) (RemoteItem, error)
	// DownloadFile downloads a file to DestPath using .part + Range resume + MD5 verify + atomic rename.
	DownloadFile(ctx context.Context, req DownloadRequest) error
	// TrashFile moves a remote file or folder to the cloud trash (never permanent delete).
	TrashFile(ctx context.Context, fileID string) error
}
