package gdrive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	stdsync "sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"lightdesk/internal/sync"
)

func writeJSON(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Error(err)
	}
}

type testServer struct {
	URL       string
	client    *http.Client
	stop      func()
	inProcess bool
}

func (s *testServer) Client() *http.Client { return s.client }
func (s *testServer) Close()               { s.stop() }

type handlerTransport struct{ handler http.Handler }

func (transport handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	recorder := httptest.NewRecorder()
	transport.handler.ServeHTTP(recorder, req)
	resp := recorder.Result()
	resp.Request = req
	return resp, nil
}

func newTestServer(t *testing.T, handler http.Handler) *testServer {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err == nil {
		listener.Close()
		server := httptest.NewServer(handler)
		return &testServer{URL: server.URL, client: server.Client(), stop: server.Close}
	}
	if !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EACCES) {
		t.Fatal(err)
	}
	return &testServer{
		URL: "http://drive.test", client: &http.Client{Transport: handlerTransport{handler: handler}},
		stop: func() {}, inProcess: true,
	}
}

func testOptions(t *testing.T, server *testServer) Options {
	t.Helper()
	return Options{
		ClientID: "desktop", ClientSecret: "secret", TokenFile: filepath.Join(t.TempDir(), "oauth", "token.json"),
		APIBaseURL: server.URL + "/drive/v3", UploadBaseURL: server.URL + "/upload/drive/v3",
		AuthURL: server.URL + "/authorize", TokenURL: server.URL + "/token",
		Proxy: sync.ProxyConfig{Mode: sync.ProxyDirect}, HTTPClient: server.Client(),
	}
}

func authenticatedProvider(t *testing.T, server *testServer) *Provider {
	t.Helper()
	opts := testOptions(t, server)
	if err := newTokenStore(opts).save(t.Context(), oauthToken{AccessToken: "access", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return NewProvider(opts)
}

func TestOAuthPKCELoopbackRefreshAndSignOut(t *testing.T) {
	type authorization struct{ challenge, redirect string }
	var expected atomic.Pointer[authorization]
	var refreshed atomic.Int32
	var rejectAccess atomic.Bool
	server := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if r.Method != http.MethodPost || r.Form.Get("client_id") != "desktop" || r.Form.Get("client_secret") != "secret" {
				t.Errorf("token request = %s %v", r.Method, r.Form)
			}
			switch r.Form.Get("grant_type") {
			case "authorization_code":
				verifier := r.Form.Get("code_verifier")
				sum := sha256.Sum256([]byte(verifier))
				attempt := expected.Load()
				if attempt == nil || len(verifier) < 43 || base64.RawURLEncoding.EncodeToString(sum[:]) != attempt.challenge ||
					r.Form.Get("redirect_uri") != attempt.redirect || r.Form.Get("code") != "code" {
					t.Error("invalid PKCE exchange")
				}
				writeJSON(t, w, map[string]any{"access_token": "first", "refresh_token": "refresh", "expires_in": 3600})
			case "refresh_token":
				if r.Form.Get("refresh_token") != "refresh" {
					t.Error("refresh token was not retained")
				}
				token := fmt.Sprintf("new-%d", refreshed.Add(1))
				writeJSON(t, w, map[string]any{"access_token": token, "expires_in": 3600})
			default:
				t.Errorf("unexpected grant type %s", r.Form.Get("grant_type"))
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/drive/v3/about":
			access := r.Header.Get("Authorization")
			if rejectAccess.Load() && access == "Bearer first" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if access != "Bearer first" && !strings.HasPrefix(access, "Bearer new-") {
				t.Errorf("unexpected bearer authentication: %q", access)
			}
			fmt.Fprint(w, `{"user":{"emailAddress":"user@example.com","displayName":"User"},"storageQuota":{"limit":"100","usage":"20"}}`)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	if server.inProcess {
		t.Skip("sandbox blocks the OAuth loopback listener")
	}

	opts := testOptions(t, server)
	t.Setenv("LIGHTDESK_GDRIVE_CLIENT_ID", opts.ClientID)
	t.Setenv("LIGHTDESK_GDRIVE_CLIENT_SECRET", opts.ClientSecret)
	opts.ClientID, opts.ClientSecret = "", ""
	opts.OpenBrowser = func(link string) error {
		u, err := url.Parse(link)
		if err != nil {
			return err
		}
		q := u.Query()
		redirect := q.Get("redirect_uri")
		expected.Store(&authorization{q.Get("code_challenge"), redirect})
		if q.Get("code_challenge_method") != "S256" || q.Get("scope") != driveScope || q.Get("state") == "" ||
			q.Get("access_type") != "offline" || q.Get("client_id") != "desktop" ||
			!strings.HasPrefix(redirect, "http://127.0.0.1:") || !strings.HasSuffix(redirect, "/oauth/callback") {
			t.Errorf("authorize URL = %s", link)
		}
		for _, reply := range []struct {
			state  string
			status int
		}{{"wrong", http.StatusBadRequest}, {q.Get("state"), http.StatusOK}} {
			response, err := server.Client().Get(redirect + "?state=" + url.QueryEscape(reply.state) + "&code=code")
			if err != nil {
				return err
			}
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
			if response.StatusCode != reply.status {
				t.Errorf("loopback HTTP %d, want %d", response.StatusCode, reply.status)
			}
		}
		return nil
	}

	p := NewProvider(opts)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	info, err := p.Authenticate(ctx)
	if err != nil || !p.IsAuthenticated() || !info.Connected || info.Email != "user@example.com" ||
		info.DisplayName != "User" || info.QuotaLimit != 100 || info.QuotaUsed != 20 {
		t.Fatalf("authenticated account = %+v, %v", info, err)
	}
	infoFile, err := os.Stat(opts.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	if infoFile.Mode().Perm() != 0600 {
		t.Errorf("token file mode = %o", infoFile.Mode().Perm())
	}
	rejectAccess.Store(true)
	if _, err := p.GetAccountInfo(ctx); err != nil || refreshed.Load() != 1 {
		t.Fatalf("401 refresh = %v, count = %d", err, refreshed.Load())
	}
	store := newTokenStore(opts)
	token := store.load(ctx)
	if token.AccessToken != "new-1" || token.RefreshToken != "refresh" {
		t.Fatal("refresh did not persist both credentials")
	}
	token.Expiry = time.Now().Add(-time.Second)
	if err := store.save(ctx, token); err != nil {
		t.Fatal(err)
	}
	restarted := NewProvider(opts)
	if _, err := restarted.GetAccountInfo(ctx); err != nil || refreshed.Load() != 2 {
		t.Fatalf("expiry refresh after restart = %v, count = %d", err, refreshed.Load())
	}
	if err := restarted.SignOut(ctx); err != nil || restarted.IsAuthenticated() {
		t.Fatalf("sign-out: %v", err)
	}
	if _, err := os.Stat(opts.TokenFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("token file after sign-out: %v", err)
	}
}

func TestOAuthRefreshPersistsCredentials(t *testing.T) {
	var refreshes atomic.Int32
	server := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "refresh_token" ||
				r.Form.Get("refresh_token") != "refresh" || r.Form.Get("client_id") != "desktop" {
				t.Errorf("refresh request = %v, %v", r.Form, err)
			}
			refreshes.Add(1)
			fmt.Fprint(w, `{"access_token":"new","expires_in":3600}`)
		case "/drive/v3/about":
			if r.Header.Get("Authorization") == "Bearer first" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("Authorization") != "Bearer new" {
				t.Error("missing refreshed bearer")
			}
			fmt.Fprint(w, `{"user":{"emailAddress":"user@example.com"}}`)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	opts := testOptions(t, server)
	store := newTokenStore(opts)
	for _, expiry := range []time.Time{time.Now().Add(-time.Hour), time.Now().Add(time.Hour)} {
		token := oauthToken{AccessToken: "first", RefreshToken: "refresh", Expiry: expiry}
		if err := store.save(t.Context(), token); err != nil {
			t.Fatal(err)
		}
		p := NewProvider(opts)
		info, err := p.GetAccountInfo(t.Context())
		if err != nil || !info.Connected || info.Email != "user@example.com" {
			t.Fatalf("account after refresh = %+v, %v", info, err)
		}
		token = store.load(t.Context())
		if token.RefreshToken != "refresh" || token.AccessToken != "new" || time.Until(token.Expiry) < 59*time.Minute {
			t.Fatal("refreshed credentials were not persisted")
		}
	}
	if refreshes.Load() != 2 {
		t.Fatalf("refresh calls = %d", refreshes.Load())
	}
	p := NewProvider(opts)
	if err := p.SignOut(t.Context()); err != nil || p.IsAuthenticated() {
		t.Fatalf("sign-out = %v", err)
	}
}

func TestOAuthMissingClientID(t *testing.T) {
	origID, origSecret := DefaultClientID, DefaultClientSecret
	t.Cleanup(func() {
		DefaultClientID, DefaultClientSecret = origID, origSecret
	})
	DefaultClientID, DefaultClientSecret = "", ""
	t.Setenv("LIGHTDESK_GDRIVE_CLIENT_ID", "")
	t.Setenv("LIGHTDESK_GDRIVE_CLIENT_SECRET", "")
	p := NewProvider(Options{Proxy: sync.ProxyConfig{Mode: sync.ProxyDirect}})
	if _, err := p.Authenticate(t.Context()); err == nil || !strings.Contains(err.Error(), "同步设置") {
		t.Fatalf("missing client ID error = %v", err)
	}
}

func TestOAuthCredentialResolutionPriority(t *testing.T) {
	origID, origSecret := DefaultClientID, DefaultClientSecret
	t.Cleanup(func() {
		DefaultClientID, DefaultClientSecret = origID, origSecret
	})
	DefaultClientID, DefaultClientSecret = "default-client-id", "default-client-secret"
	t.Setenv("LIGHTDESK_GDRIVE_CLIENT_ID", "")
	t.Setenv("LIGHTDESK_GDRIVE_CLIENT_SECRET", "")

	// 1. Built-in default credentials are used when config and env are empty.
	if !HasDefaultCredentials() {
		t.Fatal("expected built-in default OAuth credentials to be configured")
	}
	id, secret := ResolveCredentials("", "")
	if id != DefaultClientID || secret != DefaultClientSecret {
		t.Fatalf("default credentials = (%q, %q), want (%q, %q)", id, secret, DefaultClientID, DefaultClientSecret)
	}

	// 2. Environment variables override built-in defaults without leaking default secret.
	t.Setenv("LIGHTDESK_GDRIVE_CLIENT_ID", "env-client-id")
	id, secret = ResolveCredentials("", "")
	if id != "env-client-id" || secret != "" {
		t.Fatalf("env override = (%q, %q), want (%q, %q)", id, secret, "env-client-id", "")
	}

	// 3. Explicit user settings override both environment variables and defaults.
	id, secret = ResolveCredentials("custom-id", "custom-secret")
	if id != "custom-id" || secret != "custom-secret" {
		t.Fatalf("explicit override = (%q, %q), want (%q, %q)", id, secret, "custom-id", "custom-secret")
	}
}

func TestDriveDirectoriesMergeAndListTree(t *testing.T) {
	older := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	folder := func(id, parent, name string, created time.Time) driveFile {
		return driveFile{ID: id, Parents: []string{parent}, Name: name, MimeType: folderMIME, CreatedTime: created}
	}
	files := map[string]driveFile{
		"root-id":    folder("root-id", "root", DefaultRootFolderName, older),
		"meta":       folder("meta", "root-id", ".lightdesk", older),
		"a":          folder("a", "root-id", "Album", older),
		"b":          folder("b", "root-id", "Album", older),
		"00-new":     folder("00-new", "root-id", "Album", older.Add(time.Hour)),
		"child":      {ID: "child", Name: "cafe\u0301.jpg", Parents: []string{"b"}, Size: 12, MD5Checksum: "hash"},
		"sub1":       folder("sub1", "a", "Nested", older),
		"sub2":       folder("sub2", "00-new", "Nested", older.Add(time.Hour)),
		"grandchild": {ID: "grandchild", Name: "picture.jpg", Parents: []string{"sub2"}, Size: 2},
		"hidden":     {ID: "hidden", Name: ".ignore", Parents: []string{"a"}},
	}
	var filesMu stdsync.Mutex
	server := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		filesMu.Lock()
		defer filesMu.Unlock()
		if r.Header.Get("Authorization") != "Bearer access" {
			t.Error("missing bearer authentication")
		}
		q := r.URL.Query()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/drive/v3/files":
			filter := q.Get("q")
			if !strings.Contains(filter, "trashed = false") {
				t.Errorf("file list filter = %q", filter)
			}
			found := make([]driveFile, 0)
			for _, f := range files {
				if f.Trashed || !strings.Contains(filter, driveQuote(f.Parents[0])+" in parents") {
					continue
				}
				if strings.Contains(filter, "name = ") && !strings.Contains(filter, "name = "+driveQuote(f.Name)) {
					continue
				}
				if strings.Contains(filter, "mimeType = ") && f.MimeType != folderMIME {
					continue
				}
				found = append(found, f)
			}
			writeJSON(t, w, map[string]any{"files": found})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/drive/v3/files/"):
			id := filepath.Base(r.URL.Path)
			f := files[id]
			if to := q.Get("addParents"); to != "" {
				if q.Get("removeParents") != f.Parents[0] {
					t.Errorf("move %s: %s", id, q.Encode())
				}
				f.Parents = []string{to}
			} else {
				var metadata map[string]bool
				if err := json.NewDecoder(r.Body).Decode(&metadata); err != nil || !metadata["trashed"] {
					t.Errorf("trash %s: %+v, %v", id, metadata, err)
				}
				for _, child := range files {
					if !child.Trashed && child.Parents[0] == id {
						t.Errorf("%s was trashed before %s moved", id, child.ID)
					}
				}
				f.Trashed = true
			}
			files[id] = f
			writeJSON(t, w, f)
		case r.Method == http.MethodPost && r.URL.Path == "/drive/v3/files":
			var metadata struct {
				Name, MimeType string
				Parents        []string
				AppProperties  map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&metadata); err != nil || metadata.Name != "New" ||
				metadata.MimeType != folderMIME || !slices.Equal(metadata.Parents, []string{"a"}) ||
				metadata.AppProperties["ld_origin_dev"] != "device" || metadata.AppProperties["ld_rel_hash"] != "relhash" {
				t.Errorf("new directory metadata = %+v, %v", metadata, err)
			}
			f := folder("new", "a", metadata.Name, older)
			files[f.ID] = f
			writeJSON(t, w, f)
		case r.Method == http.MethodPost && r.URL.Path == "/upload/drive/v3/files" && q.Get("uploadType") == "multipart":
			mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mediaType != "multipart/related" {
				t.Errorf("marker content type: %v, %v", mediaType, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reader := multipart.NewReader(r.Body, params["boundary"])
			for _, expected := range []string{`"name":"library.json"`, `"version":1`} {
				part, err := reader.NextPart()
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				data, err := io.ReadAll(part)
				if err != nil || !bytes.Contains(data, []byte(expected)) {
					t.Errorf("marker part = %s, %v", data, err)
				}
			}
			files["marker"] = driveFile{ID: "marker", Name: "library.json", Parents: []string{"meta"}}
			writeJSON(t, w, files["marker"])
		default:
			t.Errorf("unhandled directory request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := authenticatedProvider(t, server)
	ctx := t.Context()

	for range 2 {
		folder, err := p.EnsureAppRoot(ctx)
		if err != nil || folder.ID != "root-id" || folder.Name != DefaultRootFolderName {
			t.Fatalf("app root = %+v, %v", folder, err)
		}
	}
	list, err := p.ListPairFolders(ctx, "root-id")
	if err != nil || len(list) != 1 || list[0].ID != "a" {
		t.Fatalf("pair folders = %+v, %v", list, err)
	}
	pair, err := p.EnsurePairFolder(ctx, "root-id", "Album")
	if err != nil || pair.ID != "a" || pair.FullPath != DefaultRootFolderName+"/Album" {
		t.Fatalf("pair folder = %+v, %v", pair, err)
	}
	created, err := p.EnsureFolder(ctx, "a", "New", "device", "relhash")
	if err != nil || created.ID != "new" || !created.IsDir {
		t.Fatalf("new folder = %+v, %v", created, err)
	}
	items, err := p.ListTree(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	var paths, ids []string
	for _, item := range items {
		paths, ids = append(paths, item.RelPath), append(ids, item.ID)
	}
	if !slices.Equal(paths, []string{"Nested", "Nested/picture.jpg", "New", "café.jpg"}) ||
		!slices.Equal(ids, []string{"sub1", "grandchild", "new", "child"}) || items[3].ParentID != "a" {
		t.Fatalf("tree = %+v", items)
	}
}

func TestDriveResumableUpload(t *testing.T) {
	content := bytes.Repeat([]byte("x"), chunkAlignment+3)
	source := filepath.Join(t.TempDir(), "file.jpg")
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	md5, err := sync.FileMD5(source)
	if err != nil {
		t.Fatal(err)
	}
	modified := time.Date(2025, 5, 5, 0, 0, 0, 0, time.UTC)
	var inits, chunks, statusQueries atomic.Int32
	var badSum atomic.Bool
	var expired atomic.Bool
	var overwrite atomic.Bool
	server := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/upload/drive/v3/files"):
			inits.Add(1)
			method, path := http.MethodPost, "/upload/drive/v3/files"
			if overwrite.Load() {
				method, path = http.MethodPatch, path+"/existing"
			}
			data := struct {
				Name          string
				Parents       []string
				ModifiedTime  time.Time
				AppProperties map[string]string
			}{}
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
				t.Error(err)
			}
			if r.Method != method || r.URL.Path != path || r.URL.Query().Get("uploadType") != "resumable" ||
				r.Header.Get("X-Upload-Content-Length") != strconv.Itoa(len(content)) ||
				!data.ModifiedTime.Equal(modified) || data.Name != "file.jpg" ||
				data.AppProperties["ld_rel_hash"] != sync.RelPathHash("folder/file.jpg") ||
				data.AppProperties["ld_origin_dev"] != "device" ||
				(method == http.MethodPost && !slices.Equal(data.Parents, []string{"parent"})) {
				t.Errorf("upload init = %v %+v", r, data)
			}
			w.Header().Set("Location", "/session")
		case r.Method == http.MethodPut && r.URL.Path == "/session":
			cr := r.Header.Get("Content-Range")
			start, end := 0, chunkAlignment
			if strings.HasPrefix(cr, "bytes */") {
				statusQueries.Add(1)
				if cr != fmt.Sprintf("bytes */%d", len(content)) || r.ContentLength != 0 {
					t.Errorf("query = %q length %d", cr, r.ContentLength)
				}
				if expired.Swap(false) {
					w.WriteHeader(http.StatusGone)
					return
				}
				w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", chunkAlignment-1))
				w.WriteHeader(308)
				return
			}
			chunks.Add(1)
			if strings.HasPrefix(cr, "bytes "+strconv.Itoa(chunkAlignment)+"-") {
				start, end = chunkAlignment, len(content)
			}
			want := fmt.Sprintf("bytes %d-%d/%d", start, end-1, len(content))
			body, err := io.ReadAll(r.Body)
			if err != nil || cr != want || !bytes.Equal(body, content[start:end]) {
				t.Errorf("chunk: range %s (want %s), length %d, %v", cr, want, len(body), err)
			}
			if end < len(content) {
				w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", end-1))
				w.WriteHeader(308)
				return
			}
			actual := md5
			if badSum.Load() {
				actual = "wrong"
			}
			writeJSON(t, w, map[string]any{"id": "existing", "name": "file.jpg", "md5Checksum": actual, "size": strconv.Itoa(len(content))})
		default:
			t.Errorf("unhandled upload request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	p := authenticatedProvider(t, server)
	interrupted := errors.New("interrupted after first chunk")
	var checkpoint sync.TransferSession
	var saved []int64
	req := sync.UploadRequest{PairID: "pair", RelPath: "folder/file.jpg", ParentID: "parent", LocalPath: source, ModTime: modified,
		Size: int64(len(content)), MD5: md5, OriginDevice: "device", ChunkSize: chunkAlignment + 17,
		SaveSession: func(current sync.TransferSession) error {
			checkpoint = current
			saved = append(saved, current.Offset)
			if current.Offset != 0 {
				return interrupted
			}
			return nil
		},
	}
	if _, err := p.UploadFile(t.Context(), req); !errors.Is(err, interrupted) ||
		!slices.Equal(saved, []int64{0, chunkAlignment}) || checkpoint.SessionURI != server.URL+"/session" {
		t.Fatalf("interrupted upload checkpoint = %+v, writes %v, %v", checkpoint, saved, err)
	}
	req.Resume = &checkpoint
	var completed int64
	var transferred int64
	req.OnTransferBytes = func(bytes int64, elapsed time.Duration) {
		if elapsed <= 0 {
			t.Errorf("upload bytes reported without an elapsed time: %s", elapsed)
		}
		transferred += bytes
	}
	req.OnProgress = func(done, total int64) {
		if total != int64(len(content)) {
			t.Errorf("total progress = %d", total)
		}
		completed = done
	}
	req.SaveSession = nil
	result, err := p.UploadFile(t.Context(), req)
	if err != nil || result.ID != "existing" || result.RelPath != req.RelPath || result.MD5 != md5 ||
		inits.Load() != 1 || statusQueries.Load() != 1 || chunks.Load() != 2 || completed != req.Size || transferred != 3 {
		t.Fatalf("resumed upload = %+v, %v; init=%d status=%d chunks=%d progress=%d transferred=%d", result, err,
			inits.Load(), statusQueries.Load(), chunks.Load(), completed, transferred)
	}
	expired.Store(true)
	overwrite.Store(true)
	badSum.Store(true)
	req.ExistingID = "existing"
	if _, err := p.UploadFile(t.Context(), req); err == nil || !strings.Contains(err.Error(), "MD5") ||
		inits.Load() != 2 || statusQueries.Load() != 2 || chunks.Load() != 4 {
		t.Fatalf("expired-session overwrite with bad MD5 = %v, init=%d status=%d chunks=%d",
			err, inits.Load(), statusQueries.Load(), chunks.Load())
	}
}

func TestDriveAtomicDownload(t *testing.T) {
	const content = "abcdef"
	const checksum = "e80b5017098950fc58aad83c8c14978e"
	cases := []struct {
		name              string
		forceFull, badMD5 bool
	}{{"206 resumes partial", false, false}, {"200 replaces partial", true, false}, {"checksum protects original", false, true}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "file.jpg")
			if err := os.WriteFile(dest, []byte("original"), 0644); err != nil {
				t.Fatal(err)
			}
			var attempts atomic.Int32
			server := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/drive/v3/files/file" || r.URL.Query().Get("alt") != "media" {
					t.Errorf("download request = %s", r.URL)
				}
				if attempts.Add(1) == 1 {
					if r.Header.Get("Range") != "" {
						t.Error("unexpected range on first request")
					}
					w.Header().Set("Content-Length", strconv.Itoa(len(content)))
					fmt.Fprint(w, content[:3])
					return
				}
				if r.Header.Get("Range") != "bytes=3-" {
					t.Errorf("resume range = %s", r.Header.Get("Range"))
				}
				if tc.forceFull {
					fmt.Fprint(w, content)
					return
				}
				w.Header().Set("Content-Range", "bytes 3-5/6")
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, content[3:])
			}))
			defer server.Close()
			p := authenticatedProvider(t, server)
			var checkpoint sync.TransferSession
			var progress, transferred int64
			when := time.Date(2025, 1, 3, 4, 0, 0, 0, time.UTC)
			req := sync.DownloadRequest{PairID: "pair", RelPath: "file.jpg", DestPath: dest, RemoteID: "file",
				ExpectedMD5: checksum, Size: int64(len(content)), ModTime: when,
				OnProgress: func(done, _ int64) {
					progress = done
				},
				OnTransferBytes: func(bytes int64, _ time.Duration) {
					transferred += bytes
				},
				SaveSession: func(current sync.TransferSession) error {
					data, err := os.ReadFile(dest)
					if err != nil || string(data) != "original" {
						t.Errorf("destination modified before publication: %s, %v", data, err)
					}
					checkpoint = current
					return nil
				},
			}
			if tc.badMD5 {
				req.ExpectedMD5 = "invalid"
			}
			err := p.DownloadFile(t.Context(), req)
			if err == nil || checkpoint.Offset != 3 || checkpoint.Direction != sync.DirectionDownload ||
				filepath.Base(checkpoint.TempPath) != ".lightdesk-dl-"+sync.RelPathHash(req.RelPath)+".part" || progress != 3 {
				t.Fatalf("interrupt = %+v, progress=%d, %v", checkpoint, progress, err)
			}
			temp := checkpoint.TempPath
			previous := checkpoint
			req.Resume = &previous
			transferred = 0
			err = p.DownloadFile(t.Context(), req)
			wantTransferred := int64(len(content)) - previous.Offset
			if tc.forceFull {
				wantTransferred = int64(len(content))
			}
			if transferred != wantTransferred {
				t.Fatalf("resumed download reported %d new bytes, want %d", transferred, wantTransferred)
			}
			data, readErr := os.ReadFile(dest)
			if tc.badMD5 {
				if err == nil || !strings.Contains(err.Error(), "MD5") || readErr != nil || string(data) != "original" {
					t.Fatalf("bad MD5 result: data=%q error=%v read error=%v", data, err, readErr)
				}
			} else {
				info, statErr := os.Stat(dest)
				if err != nil || readErr != nil || statErr != nil || string(data) != content ||
					!info.ModTime().Equal(when) || progress != req.Size {
					t.Fatalf("published download: data=%q info=%+v progress=%d err=%v read=%v stat=%v", data, info, progress, err, readErr, statErr)
				}
			}
			if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("partial remains: %v", err)
			}
		})
	}
}

func TestDriveChangesAndBackoff(t *testing.T) {
	var requests atomic.Int32
	server := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/drive/v3/changes/startPageToken":
			switch requests.Add(1) {
			case 1:
				w.WriteHeader(http.StatusTooManyRequests)
			case 2:
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error":{"errors":[{"reason":"userRateLimitExceeded"}]}}`)
			case 3:
				w.WriteHeader(http.StatusServiceUnavailable)
			default:
				fmt.Fprint(w, `{"startPageToken":"start"}`)
			}
		case "/drive/v3/changes":
			switch token := r.URL.Query().Get("pageToken"); token {
			case "start":
				fmt.Fprint(w, `{"nextPageToken":"middle","changes":[{"fileId":"first","file":{"id":"first","name":"name","parents":["parent"],"size":"3","version":"2","appProperties":{"ld_origin_dev":"other"}}}]}`)
			case "middle":
				fmt.Fprint(w, `{"newStartPageToken":"end","changes":[{"fileId":"gone","removed":true}]}`)
			default:
				t.Errorf("unexpected page token %q", token)
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			t.Errorf("unexpected changes request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := authenticatedProvider(t, server)
	started := time.Now()
	token, err := p.GetStartPageToken(t.Context())
	if err != nil || token != "start" || requests.Load() != 4 || time.Since(started) < 700*time.Millisecond {
		t.Fatalf("retry result: %q %v attempts %d elapsed %v", token, err, requests.Load(), time.Since(started))
	}
	page, err := p.ListChanges(t.Context(), token)
	if err != nil || page.NextPageToken != "end" || len(page.Changes) != 2 || !page.Changes[1].Removed || page.Changes[1].Item != nil {
		t.Fatalf("changes = %+v, %v", page, err)
	}
	item := page.Changes[0].Item
	if item == nil || item.ParentID != "parent" || item.OriginDevice != "other" || item.Size != 3 || item.Revision != "2" {
		t.Errorf("first change = %+v", item)
	}
}

func TestDriveProxyAndConnection(t *testing.T) {
	var direct, proxied atomic.Int32
	api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		direct.Add(1)
		if r.URL.Path != "/drive/v3/about" {
			t.Errorf("connection probe = %s", r.URL)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer api.Close()
	proxy := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		if r.URL.Scheme != "http" || r.URL.Path != "/drive/v3/about" {
			t.Errorf("proxy probe = %s", r.URL)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer proxy.Close()

	opts := testOptions(t, api)
	p := NewProvider(opts)
	if err := p.TestConnection(t.Context()); err != nil || direct.Load() != 1 {
		t.Fatalf("direct connection: %v, calls %d", err, direct.Load())
	}
	p.UpdateConfig("desktop", "", sync.ProxyConfig{Mode: sync.ProxyCustom, Address: proxy.URL})
	if api.inProcess {
		transport, ok := p.httpClient().Transport.(*http.Transport)
		req, err := http.NewRequest(http.MethodGet, opts.APIBaseURL+"/about", nil)
		if !ok || err != nil {
			t.Fatalf("HTTP proxy transport = %v, %v", p.httpClient().Transport, err)
		}
		target, err := transport.Proxy(req)
		if err != nil || target == nil || target.String() != proxy.URL {
			t.Fatalf("HTTP proxy route = %v, %v", target, err)
		}
	} else if err := p.TestConnection(t.Context()); err != nil || proxied.Load() != 1 || direct.Load() != 1 {
		t.Fatalf("HTTP proxy connection: %v, proxy=%d direct=%d", err, proxied.Load(), direct.Load())
	}
	p.UpdateConfig("desktop", "", sync.ProxyConfig{Mode: sync.ProxyCustom, Address: "ftp://invalid:21"})
	if err := p.TestConnection(t.Context()); err == nil || !strings.Contains(err.Error(), "代理") {
		t.Fatalf("invalid proxy connection: %v", err)
	}
	p.UpdateConfig("desktop", "", sync.ProxyConfig{Mode: sync.ProxyCustom, Address: "socks5://localhost:1080"})
	transport, ok := p.httpClient().Transport.(*http.Transport)
	if !ok || transport.Proxy != nil || transport.DialContext == nil {
		t.Errorf("unexpected SOCKS transport %v", p.httpClient().Transport)
	}
	settings := parseSystemProxy(`<dictionary> {
  HTTPEnable : 1
  HTTPProxy : local-http
  HTTPPort : 8080
  HTTPSEnable : 1
  HTTPSProxy : local-https
  HTTPSPort : 8443
  SOCKSEnable : 1
  SOCKSProxy : local-socks
  SOCKSPort : 1080
  ExcludeSimpleHostnames : 1
  ExceptionsList : <array> {
    0 : *.example.local
    1 : 10.0.0.0/8
  }
}`)
	var got []string
	for _, target := range []string{"http://google.com", "https://google.com", "ftp://google.com", "https://a.example.local", "http://10.1.2.3", "http://intranet"} {
		u, _ := url.Parse(target)
		value := settings.forURL(u)
		if value == nil {
			got = append(got, "")
		} else {
			got = append(got, value.String())
		}
	}
	want := []string{"http://local-http:8080", "http://local-https:8443", "socks5://local-socks:1080", "", "", ""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("system proxies = %v, want %v", got, want)
	}
}

func TestOAuthPKCEChallengeAndCallbackState(t *testing.T) {
	p := NewProvider(Options{AuthURL: "https://accounts.example/authorize?existing=1", Proxy: sync.ProxyConfig{Mode: sync.ProxyDirect}})
	const redirect = "http://127.0.0.1:30001/oauth/callback"
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	const state = "state"
	link, err := p.authorizationURL("desktop", redirect, state, verifier)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("existing") != "1" || q.Get("client_id") != "desktop" || q.Get("redirect_uri") != redirect ||
		q.Get("state") != state || q.Get("scope") != driveScope || q.Get("response_type") != "code" ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("authorization request = %s", u)
	}
	results := make(chan callbackResult, 1)
	handler := oauthCallbackHandler(state, results)
	for _, tc := range []struct {
		path   string
		status int
		result callbackResult
	}{
		{"/other?state=state&code=code", http.StatusNotFound, callbackResult{}},
		{"/oauth/callback?state=wrong&code=wrong", http.StatusBadRequest, callbackResult{}},
		{"/oauth/callback?state=state&error=access_denied", http.StatusBadRequest, callbackResult{failure: "access_denied"}},
		{"/oauth/callback?state=state&code=code", http.StatusOK, callbackResult{code: "code"}},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if response.Code != tc.status {
			t.Errorf("%s returned HTTP %d, want %d", tc.path, response.Code, tc.status)
		}
		select {
		case result := <-results:
			if result != tc.result {
				t.Errorf("%s result = %+v, want %+v", tc.path, result, tc.result)
			}
		default:
			if tc.result != (callbackResult{}) {
				t.Errorf("%s did not deliver a callback result", tc.path)
			}
		}
	}
}

func TestTokenStoreFallsBackWhenKeychainIsUnavailable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	store := tokenStore{file: filepath.Join(t.TempDir(), "credentials", "drive.json"), keychain: true}
	token := oauthToken{AccessToken: "test-access", RefreshToken: "test-refresh", Expiry: time.Now().UTC().Truncate(time.Second)}
	if err := store.save(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	if loaded := store.load(t.Context()); loaded != token {
		t.Fatal("failed to load fallback credential")
	}
	info, err := os.Stat(store.file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("fallback token file mode = %o", info.Mode().Perm())
	}
	if err := store.clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fallback file after clear: %v", err)
	}
}
