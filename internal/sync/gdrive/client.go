package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	stdsync "sync"
	"time"

	"golang.org/x/net/http/httpproxy"
	netproxy "golang.org/x/net/proxy"
	"lightdesk/internal/sync"
)

const (
	DefaultRootFolderName = sync.DefaultRootFolderName
	folderMIME            = "application/vnd.google-apps.folder"
	fileFields            = "id,name,mimeType,parents,size,md5Checksum,modifiedTime,createdTime,headRevisionId,version,trashed,appProperties"
	maxAttempts           = 5
)

type Options struct {
	ClientID      string
	ClientSecret  string
	TokenFile     string
	UseKeychain   bool
	Proxy         sync.ProxyConfig
	APIBaseURL    string
	UploadBaseURL string
	AuthURL       string
	TokenURL      string
	OpenBrowser   func(url string) error
	HTTPClient    *http.Client
}

type Provider struct {
	apiBase, uploadBase, authURL, tokenURL string
	openBrowser                            func(string) error
	tokens                                 tokenStore

	authMu                 stdsync.Mutex
	clientID, clientSecret string
	authGeneration         uint64
	token                  oauthToken
	tokenLoaded            bool

	clientMu       stdsync.RWMutex
	client         *http.Client
	injectedClient *http.Client
	proxy          sync.ProxyConfig

	directoryMu stdsync.Mutex
	deviceMu    stdsync.Mutex
	downloads   stdsync.Map
	writes      writeLimiter
}

var (
	_ sync.RemoteProvider          = (*Provider)(nil)
	_ sync.ConfigurableProvider    = (*Provider)(nil)
	_ sync.OAuthCredentialProvider = (*Provider)(nil)
	_ sync.ProviderMetadata        = (*Provider)(nil)
)

func NewProvider(opts Options) *Provider {
	if opts.APIBaseURL == "" {
		opts.APIBaseURL = "https://www.googleapis.com/drive/v3"
	}
	if opts.UploadBaseURL == "" {
		opts.UploadBaseURL = "https://www.googleapis.com/upload/drive/v3"
	}
	if opts.AuthURL == "" {
		opts.AuthURL = "https://accounts.google.com/o/oauth2/v2/auth"
	}
	if opts.TokenURL == "" {
		opts.TokenURL = "https://oauth2.googleapis.com/token"
	}
	if opts.OpenBrowser == nil {
		opts.OpenBrowser = openBrowser
	}
	if opts.TokenFile == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			opts.TokenFile = filepath.Join(dir, "lightdesk", "gdrive-token.json")
		}
	}
	p := &Provider{
		apiBase: strings.TrimRight(opts.APIBaseURL, "/"), uploadBase: strings.TrimRight(opts.UploadBaseURL, "/"),
		authURL: opts.AuthURL, tokenURL: opts.TokenURL, openBrowser: opts.OpenBrowser,
		tokens: newTokenStore(opts), injectedClient: opts.HTTPClient,
	}
	p.UpdateConfig(opts.ClientID, opts.ClientSecret, opts.Proxy)
	return p
}

func (p *Provider) Name() string { return "gdrive" }

func (p *Provider) DefaultRootFolderName() string { return DefaultRootFolderName }

func (p *Provider) UpdateConfig(clientID, clientSecret string, proxy sync.ProxyConfig) {
	id, secret := p.ResolveCredentials(clientID, clientSecret)
	proxy.Mode = proxy.Mode.Normalize()
	proxy.Address = strings.TrimSpace(proxy.Address)

	p.authMu.Lock()
	defer p.authMu.Unlock()
	if p.clientID != id || p.clientSecret != secret {
		p.authGeneration++
		p.clientID, p.clientSecret = id, secret
	}
	p.clientMu.Lock()
	defer p.clientMu.Unlock()
	if p.client != nil && p.proxy == proxy && proxy.Mode != sync.ProxySystem {
		return
	}
	old := p.client
	p.client, p.proxy = makeClient(p.injectedClient, proxy), proxy
	if old != nil {
		old.CloseIdleConnections()
	}
}

func (p *Provider) httpClient() *http.Client {
	p.clientMu.RLock()
	defer p.clientMu.RUnlock()
	return p.client
}

type failedTransport struct{ err error }

func (t failedTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, t.err
}

func makeClient(injected *http.Client, cfg sync.ProxyConfig) *http.Client {
	client := http.Client{}
	if injected != nil {
		client = *injected
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if injected != nil && injected.Transport != nil {
		if _, ok := injected.Transport.(*http.Transport); !ok && cfg.Mode.Normalize() != sync.ProxyCustom {
			return &client
		}
	}
	base := http.DefaultTransport.(*http.Transport)
	if injected != nil {
		if transport, ok := injected.Transport.(*http.Transport); ok {
			base = transport
		}
	}
	transport := base.Clone()
	if transport.ResponseHeaderTimeout == 0 {
		transport.ResponseHeaderTimeout = 30 * time.Second
	}
	switch cfg.Mode.Normalize() {
	case sync.ProxyDirect:
		transport.Proxy = nil
	case sync.ProxyCustom:
		if err := configureCustomProxy(transport, cfg.Address); err != nil {
			client.Transport = failedTransport{err}
			return &client
		}
	case sync.ProxySystem:
		transport.Proxy = systemProxy()
	}
	client.Transport = transport
	return &client
}

func configureCustomProxy(transport *http.Transport, address string) error {
	if address != "" && !strings.Contains(address, "://") {
		address = "http://" + address
	}
	proxyURL, err := url.Parse(address)
	if err != nil || proxyURL.Hostname() == "" || (proxyURL.Path != "" && proxyURL.Path != "/") ||
		proxyURL.RawQuery != "" || proxyURL.Fragment != "" {
		return errors.New("Google Drive 自定义代理地址无效")
	}
	switch proxyURL.Scheme {
	case "http", "https":
		transport.Proxy = http.ProxyURL(proxyURL)
	case "socks5", "socks5h":
		var auth *netproxy.Auth
		if proxyURL.User != nil {
			password, _ := proxyURL.User.Password()
			auth = &netproxy.Auth{User: proxyURL.User.Username(), Password: password}
		}
		host := proxyURL.Host
		if proxyURL.Port() == "" {
			host = net.JoinHostPort(proxyURL.Hostname(), "1080")
		}
		dialer, err := netproxy.SOCKS5("tcp", host, auth, &net.Dialer{Timeout: 30 * time.Second})
		if err != nil {
			return errors.New("无法配置 Google Drive SOCKS5 代理")
		}
		transport.Proxy = nil
		transport.DialContext = dialer.(netproxy.ContextDialer).DialContext
	default:
		return errors.New("Google Drive 代理仅支持 HTTP、HTTPS 或 SOCKS5")
	}
	return nil
}

func systemProxy() func(*http.Request) (*url.URL, error) {
	env := httpproxy.FromEnvironment()
	settings := systemProxySettings{}
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if data, err := exec.CommandContext(ctx, "scutil", "--proxy").Output(); err == nil {
			settings = parseSystemProxy(string(data))
		}
	}
	envProxy := env.ProxyFunc()
	return func(r *http.Request) (*url.URL, error) {
		var configured string
		switch r.URL.Scheme {
		case "http":
			configured = env.HTTPProxy
		case "https":
			configured = env.HTTPSProxy
		}
		if configured != "" {
			return envProxy(r.URL)
		}
		if fallback := settings.forURL(r.URL); fallback != nil {
			// Apply environment exclusions to the matching macOS proxy as well.
			cfg := httpproxy.Config{HTTPProxy: fallback.String(), HTTPSProxy: fallback.String(), NoProxy: env.NoProxy}
			return cfg.ProxyFunc()(r.URL)
		}
		return nil, nil
	}
}

type systemProxySettings struct {
	http, https, socks *url.URL
	exceptions         []string
	excludeSimple      bool
}

func parseSystemProxy(raw string) systemProxySettings {
	fields := make(map[string]string)
	var settings systemProxySettings
	inExceptions := false
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if inExceptions && line == "}" {
			inExceptions = false
			continue
		}
		key, value, ok := strings.Cut(line, " : ")
		if !ok {
			continue
		}
		if key == "ExceptionsList" {
			inExceptions = true
			continue
		}
		if inExceptions {
			settings.exceptions = append(settings.exceptions, strings.ToLower(value))
			continue
		}
		fields[key] = value
	}
	parse := func(key, scheme string) *url.URL {
		if fields[key+"Enable"] != "1" || fields[key+"Proxy"] == "" || fields[key+"Port"] == "" {
			return nil
		}
		return &url.URL{Scheme: scheme, Host: net.JoinHostPort(fields[key+"Proxy"], fields[key+"Port"])}
	}
	settings.http = parse("HTTP", "http")
	settings.https = parse("HTTPS", "http")
	settings.socks = parse("SOCKS", "socks5")
	settings.excludeSimple = fields["ExcludeSimpleHostnames"] == "1"
	return settings
}

func (s systemProxySettings) forURL(u *url.URL) *url.URL {
	host := strings.ToLower(u.Hostname())
	if s.excludeSimple && !strings.ContainsAny(host, ".:") {
		return nil
	}
	for _, exception := range s.exceptions {
		if _, cidr, err := net.ParseCIDR(exception); err == nil && cidr.Contains(net.ParseIP(host)) {
			return nil
		}
		if matched, _ := path.Match(exception, host); matched || strings.HasPrefix(exception, ".") && strings.HasSuffix(host, exception) {
			return nil
		}
	}
	if u.Scheme == "https" && s.https != nil {
		return s.https
	}
	if u.Scheme == "http" && s.http != nil {
		return s.http
	}
	return s.socks
}

type writeLimiter struct {
	mu     stdsync.Mutex
	last   time.Time
	tokens float64
}

func (l *writeLimiter) wait(ctx context.Context) error {
	const burst, rate = 8, 8
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		l.mu.Lock()
		now := time.Now()
		if l.last.IsZero() {
			l.tokens = burst
		} else {
			l.tokens = min(burst, l.tokens+now.Sub(l.last).Seconds()*rate)
		}
		l.last = now
		if l.tokens >= 1 {
			l.tokens--
			l.mu.Unlock()
			return nil
		}
		delay := time.Duration((1-l.tokens)/rate*float64(time.Second)) + time.Nanosecond
		l.mu.Unlock()
		if err := waitContext(ctx, delay); err != nil {
			return err
		}
	}
}

func waitContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func endpoint(base, resource string, query url.Values) string {
	link := base + resource
	if len(query) > 0 {
		link += "?" + query.Encode()
	}
	return link
}

type driveError struct {
	status             int
	reason, retryAfter string
}

func (e *driveError) Error() string {
	if e.reason == "" {
		return fmt.Sprintf("Google Drive 返回 HTTP %d", e.status)
	}
	return fmt.Sprintf("Google Drive 返回 HTTP %d (%s)", e.status, e.reason)
}

func responseError(resp *http.Response) *driveError {
	result := &driveError{status: resp.StatusCode, retryAfter: resp.Header.Get("Retry-After")}
	var body struct {
		Error struct {
			Errors []struct{ Reason string } `json:"errors"`
		} `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body) == nil {
		for _, detail := range body.Error.Errors {
			switch detail.Reason {
			case "rateLimitExceeded", "userRateLimitExceeded":
				result.reason = detail.Reason
			}
		}
	}
	return result
}

func (e *driveError) retryable() bool {
	return e.status == 429 || e.status >= 500 || (e.status == 403 && e.reason != "")
}

func retryDelay(attempt int, hint string) time.Duration {
	delay := (100 * time.Millisecond) << attempt
	delay += time.Duration(rand.Int64N(int64(delay / 2)))
	if seconds, err := strconv.Atoi(hint); err == nil && seconds >= 0 {
		return max(delay, time.Duration(min(seconds, 60))*time.Second)
	}
	if at, err := http.ParseTime(hint); err == nil {
		return max(delay, min(60*time.Second, time.Until(at)))
	}
	return delay
}

var errDriveNetwork = errors.New("Google Drive 请求失败，请检查网络和代理设置")

func requestError(ctx context.Context, service string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if service == "Google Drive" {
		return errDriveNetwork
	}
	return fmt.Errorf("%s 请求失败，请检查网络和代理设置", service)
}

type requestBody interface {
	io.ReaderAt
	io.Seeker
}

// do returns successful responses and resumable-upload 308 acknowledgments.
func (p *Provider) do(ctx context.Context, method, link string, headers http.Header, body requestBody, resume, authenticated bool) (*http.Response, error) {
	var rejected string
	refreshed := false
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, link, nil)
		if err != nil {
			return nil, errors.New("Google Drive 请求地址无效")
		}
		if headers != nil {
			req.Header = headers.Clone()
		}
		if body != nil {
			length, err := body.Seek(0, io.SeekEnd)
			if err != nil {
				return nil, err
			}
			req.ContentLength = length
			if length > 0 {
				req.Body = io.NopCloser(io.NewSectionReader(body, 0, length))
			}
		}
		var token string
		if authenticated {
			token, err = p.accessToken(ctx, rejected)
			if err != nil {
				return nil, err
			}
			rejected = ""
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if method != http.MethodGet && method != http.MethodHead {
			if err := p.writes.wait(ctx); err != nil {
				return nil, err
			}
		}
		client := p.httpClient()
		if transport, ok := client.Transport.(failedTransport); ok {
			return nil, transport.err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, requestError(ctx, "Google Drive")
		}
		if (resp.StatusCode >= 200 && resp.StatusCode < 300) || (resume && resp.StatusCode == 308) {
			return resp, nil
		}
		failure := responseError(resp)
		resp.Body.Close()
		if authenticated && !refreshed && failure.status == http.StatusUnauthorized {
			rejected, refreshed = token, true
			attempt--
			continue
		}
		if !failure.retryable() || attempt+1 >= maxAttempts || (resume && body != nil) {
			return nil, failure
		}
		if err := waitContext(ctx, retryDelay(attempt, failure.retryAfter)); err != nil {
			return nil, err
		}
	}
}

func (p *Provider) jsonRequest(ctx context.Context, method, resource string, query url.Values, input, output any) error {
	var body requestBody
	var headers http.Header
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		headers = http.Header{"Content-Type": {"application/json"}}
	}
	resp, err := p.do(ctx, method, endpoint(p.apiBase, resource, query), headers, body, false, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if output != nil {
		return json.NewDecoder(resp.Body).Decode(output)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

const accountFields = "user(emailAddress,displayName),storageQuota(limit,usage)"

func (p *Provider) GetAccountInfo(ctx context.Context) (sync.AccountInfo, error) {
	var data struct {
		User struct {
			EmailAddress, DisplayName string
		}
		StorageQuota struct {
			Limit int64 `json:"limit,string"`
			Usage int64 `json:"usage,string"`
		}
	}
	err := p.jsonRequest(ctx, http.MethodGet, "/about", url.Values{"fields": {accountFields}}, nil, &data)
	if err != nil {
		return sync.AccountInfo{}, err
	}
	return sync.AccountInfo{Email: data.User.EmailAddress, DisplayName: data.User.DisplayName,
		QuotaLimit: data.StorageQuota.Limit, QuotaUsed: data.StorageQuota.Usage, Connected: true}, nil
}

func (p *Provider) TestConnection(ctx context.Context) error {
	authenticated := p.IsAuthenticated()
	resp, err := p.do(ctx, http.MethodGet, endpoint(p.apiBase, "/about", url.Values{"fields": {"user"}}), nil, nil, false, authenticated)
	var status *driveError
	if !authenticated && errors.As(err, &status) && (status.status == 401 || status.status == 403) {
		return nil
	}
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

type driveFile struct {
	ID, Name, MimeType, MD5Checksum, HeadRevisionID, Version string
	Parents                                                  []string
	Size                                                     int64 `json:"size,string"`
	ModifiedTime, CreatedTime                                time.Time
	Trashed                                                  bool
	AppProperties                                            map[string]string
}

func (f driveFile) item() sync.RemoteItem {
	item := sync.RemoteItem{
		ID: f.ID, Name: f.Name, IsDir: f.MimeType == folderMIME, Size: f.Size, MD5: f.MD5Checksum,
		ModifiedTime: f.ModifiedTime, CreatedTime: f.CreatedTime, Revision: f.HeadRevisionID,
		Trashed: f.Trashed, OriginDevice: f.AppProperties["ld_origin_dev"],
	}
	if item.Revision == "" {
		item.Revision = f.Version
	}
	if len(f.Parents) > 0 {
		item.ParentID = f.Parents[0]
	}
	return item
}

func driveQuote(value string) string {
	return "'" + strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(value) + "'"
}

func childQuery(parentID string) string {
	return driveQuote(parentID) + " in parents and trashed = false"
}

func namedFolderQuery(parentID, name string) string {
	return childQuery(parentID) + " and name = " + driveQuote(name) + " and mimeType = " + driveQuote(folderMIME)
}

func (p *Provider) listFiles(ctx context.Context, query string) ([]driveFile, error) {
	params := url.Values{"q": {query}, "fields": {"nextPageToken,files(" + fileFields + ")"}, "pageSize": {"1000"}}
	var files []driveFile
	seen := make(map[string]bool)
	for {
		var page struct {
			Files         []driveFile
			NextPageToken string
		}
		if err := p.jsonRequest(ctx, http.MethodGet, "/files", params, nil, &page); err != nil {
			return nil, err
		}
		files = append(files, page.Files...)
		if page.NextPageToken == "" {
			return files, nil
		}
		if seen[page.NextPageToken] {
			return nil, errors.New("Google Drive 返回重复的文件分页标记")
		}
		seen[page.NextPageToken] = true
		params.Set("pageToken", page.NextPageToken)
	}
}

func fileOrder(a, b driveFile) bool {
	if !a.CreatedTime.Equal(b.CreatedTime) {
		if a.CreatedTime.IsZero() || b.CreatedTime.IsZero() {
			return !a.CreatedTime.IsZero()
		}
		return a.CreatedTime.Before(b.CreatedTime)
	}
	return a.ID < b.ID
}

func (p *Provider) mergeFolders(ctx context.Context, files []driveFile) (driveFile, error) {
	sort.Slice(files, func(i, j int) bool { return fileOrder(files[i], files[j]) })
	canonical := files[0]
	for _, duplicate := range files[1:] {
		if duplicate.ID == canonical.ID {
			continue
		}
		children, err := p.listFiles(ctx, childQuery(duplicate.ID))
		if err != nil {
			return driveFile{}, err
		}
		for _, child := range children {
			if err := p.moveFile(ctx, child.ID, duplicate.ID, canonical.ID); err != nil {
				return driveFile{}, err
			}
		}
		if err := p.TrashFile(ctx, duplicate.ID); err != nil {
			return driveFile{}, err
		}
	}
	return canonical, nil
}

func (p *Provider) moveFile(ctx context.Context, fileID, from, to string) error {
	query := url.Values{"addParents": {to}, "removeParents": {from}}
	return p.jsonRequest(ctx, http.MethodPatch, "/files/"+url.PathEscape(fileID), query, struct{}{}, nil)
}

func (p *Provider) EnsureFolder(ctx context.Context, parentID, name, originDevice, relHash string) (sync.RemoteItem, error) {
	p.directoryMu.Lock()
	defer p.directoryMu.Unlock()
	return p.ensureFolder(ctx, parentID, name, originDevice, relHash)
}

func (p *Provider) ensureFolder(ctx context.Context, parentID, name, originDevice, relHash string) (sync.RemoteItem, error) {
	if parentID == "" || name == "" {
		return sync.RemoteItem{}, errors.New("Google Drive 父目录 ID 和目录名称不能为空")
	}
	files, err := p.listFiles(ctx, namedFolderQuery(parentID, name))
	if err != nil {
		return sync.RemoteItem{}, err
	}
	if len(files) != 0 {
		chosen, err := p.mergeFolders(ctx, files)
		item := chosen.item()
		item.ParentID = parentID
		return item, err
	}
	metadata := map[string]any{"name": name, "parents": []string{parentID}, "mimeType": folderMIME}
	if originDevice != "" || relHash != "" {
		metadata["appProperties"] = appProperties(relHash, originDevice)
	}
	var file driveFile
	err = p.jsonRequest(ctx, http.MethodPost, "/files", url.Values{"fields": {fileFields}}, metadata, &file)
	if err != nil {
		return sync.RemoteItem{}, err
	}
	if file.ID == "" {
		return sync.RemoteItem{}, errors.New("Google Drive 创建目录时未返回 ID")
	}
	item := file.item()
	item.IsDir, item.ParentID, item.Name = true, parentID, name
	item.Created = true
	return item, nil
}

func appProperties(relHash, originDevice string) map[string]string {
	props := make(map[string]string)
	if relHash != "" {
		props["ld_rel_hash"] = relHash
	}
	if originDevice != "" {
		props["ld_origin_dev"] = originDevice
	}
	return props
}

func (p *Provider) EnsureAppRoot(ctx context.Context) (sync.RemoteFolder, error) {
	p.directoryMu.Lock()
	defer p.directoryMu.Unlock()
	root, err := p.ensureFolder(ctx, "root", DefaultRootFolderName, "", "")
	if err != nil {
		return sync.RemoteFolder{}, err
	}
	meta, err := p.ensureFolder(ctx, root.ID, ".lightdesk", "", "")
	if err != nil {
		return sync.RemoteFolder{}, err
	}
	files, err := p.listFiles(ctx, childQuery(meta.ID)+" and name = 'library.json' and mimeType != "+driveQuote(folderMIME))
	if err != nil {
		return sync.RemoteFolder{}, err
	}
	if len(files) == 0 {
		if err := p.createLibraryMarker(ctx, meta.ID); err != nil {
			return sync.RemoteFolder{}, err
		}
	}
	return asFolder(root, DefaultRootFolderName), nil
}

func (p *Provider) createLibraryMarker(ctx context.Context, folderID string) error {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, value := range []any{
		map[string]any{"name": "library.json", "parents": []string{folderID}},
		map[string]any{"version": 1, "application": "Lightdesk"},
	} {
		part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}})
		if err != nil {
			return err
		}
		if err := json.NewEncoder(part).Encode(value); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return err
	}
	headers := http.Header{"Content-Type": {"multipart/related; boundary=" + writer.Boundary()}}
	url := endpoint(p.uploadBase, "/files", url.Values{"uploadType": {"multipart"}})
	resp, err := p.do(ctx, http.MethodPost, url, headers, bytes.NewReader(body.Bytes()), false, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

func asFolder(item sync.RemoteItem, fullPath string) sync.RemoteFolder {
	return sync.RemoteFolder{ID: item.ID, Name: item.Name, FullPath: fullPath, CreatedTime: item.CreatedTime, Created: item.Created}
}

func (p *Provider) EnsurePairFolder(ctx context.Context, appRootID, name string) (sync.RemoteFolder, error) {
	item, err := p.EnsureFolder(ctx, appRootID, name, "", "")
	if err != nil {
		return sync.RemoteFolder{}, err
	}
	return asFolder(item, path.Join(DefaultRootFolderName, item.Name)), nil
}

func (p *Provider) ListPairFolders(ctx context.Context, appRootID string) ([]sync.RemoteFolder, error) {
	p.directoryMu.Lock()
	defer p.directoryMu.Unlock()
	files, err := p.listFiles(ctx, childQuery(appRootID)+" and mimeType = "+driveQuote(folderMIME))
	if err != nil {
		return nil, err
	}
	groups := groupFiles(files)
	var folders []sync.RemoteFolder
	for _, group := range groups {
		item, err := p.mergeFolders(ctx, group)
		if err != nil {
			return nil, err
		}
		folders = append(folders, asFolder(item.item(), path.Join(DefaultRootFolderName, item.Name)))
	}
	sort.Slice(folders, func(i, j int) bool { return folders[i].Name < folders[j].Name })
	return folders, nil
}

func validRemoteName(name string) bool {
	return !strings.ContainsAny(name, "/\\") && !sync.ShouldIgnorePath(name) && sync.ValidateCrossPlatformPath(name) == ""
}

func groupFiles(files []driveFile) map[string][]driveFile {
	groups := make(map[string][]driveFile)
	for _, f := range files {
		if !f.Trashed && validRemoteName(f.Name) {
			name := sync.NormalizeRelPath(f.Name)
			groups[name] = append(groups[name], f)
		}
	}
	return groups
}

func (p *Provider) ListTree(ctx context.Context, rootID string) ([]sync.RemoteItem, error) {
	p.directoryMu.Lock()
	defer p.directoryMu.Unlock()
	var items []sync.RemoteItem
	visited := map[string]bool{rootID: true}
	var walk func(string, string) error
	walk = func(id, prefix string) error {
		files, err := p.listFiles(ctx, childQuery(id))
		if err != nil {
			return err
		}
		for name, group := range groupFiles(files) {
			rel := path.Join(prefix, name)
			var folders []driveFile
			for _, f := range group {
				if f.MimeType == folderMIME {
					folders = append(folders, f)
				}
			}
			var chosen driveFile
			switch {
			case len(folders) == len(group):
				chosen, err = p.mergeFolders(ctx, folders)
				if err != nil {
					return err
				}
			case len(folders) > 0:
				return fmt.Errorf("Google Drive 文件与目录重名: %s", rel)
			default:
				sort.Slice(group, func(i, j int) bool { return fileOrder(group[i], group[j]) })
				chosen = group[0]
			}
			item := chosen.item()
			item.RelPath, item.ParentID = rel, id
			items = append(items, item)
			if item.IsDir && !visited[item.ID] {
				visited[item.ID] = true
				if err := walk(item.ID, rel); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(rootID, ""); err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].RelPath < items[j].RelPath })
	return items, nil
}

func (p *Provider) TrashFile(ctx context.Context, fileID string) error {
	return p.jsonRequest(ctx, http.MethodPatch, "/files/"+url.PathEscape(fileID), nil, map[string]bool{"trashed": true}, nil)
}

func (p *Provider) GetStartPageToken(ctx context.Context) (string, error) {
	var result struct{ StartPageToken string }
	err := p.jsonRequest(ctx, http.MethodGet, "/changes/startPageToken", nil, nil, &result)
	if err == nil && result.StartPageToken == "" {
		err = errors.New("Google Drive 未返回变更分页标记")
	}
	return result.StartPageToken, err
}

func (p *Provider) ListChanges(ctx context.Context, pageToken string) (sync.ChangesPage, error) {
	query := url.Values{
		"fields":         {"nextPageToken,newStartPageToken,changes(fileId,removed,file(" + fileFields + "))"},
		"includeRemoved": {"true"}, "pageSize": {"1000"},
	}
	var result sync.ChangesPage
	seen := make(map[string]bool)
	for {
		if seen[pageToken] {
			return sync.ChangesPage{}, errors.New("Google Drive 返回重复的变更分页标记")
		}
		seen[pageToken] = true
		query.Set("pageToken", pageToken)
		var page struct {
			NextPageToken, NewStartPageToken string
			Changes                          []struct {
				FileID  string
				Removed bool
				File    *driveFile
			}
		}
		if err := p.jsonRequest(ctx, http.MethodGet, "/changes", query, nil, &page); err != nil {
			return sync.ChangesPage{}, err
		}
		for _, change := range page.Changes {
			item := sync.RemoteChange{FileID: change.FileID, Removed: change.Removed}
			if !change.Removed && change.File != nil {
				file := change.File.item()
				item.Item = &file
			}
			result.Changes = append(result.Changes, item)
		}
		if page.NextPageToken == "" {
			if page.NewStartPageToken == "" {
				return sync.ChangesPage{}, errors.New("Google Drive 未返回后续变更分页标记")
			}
			result.NextPageToken = page.NewStartPageToken
			return result, nil
		}
		pageToken = page.NextPageToken
	}
}
