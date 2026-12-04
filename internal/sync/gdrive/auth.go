package gdrive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"lightdesk/internal/sync"
)

const driveScope = "https://www.googleapis.com/auth/drive.file"

// DefaultClientID and DefaultClientSecret hold optional build-time Google Drive
// Desktop OAuth credentials (drive.file scope) injected via -ldflags. Users may
// override them in Settings or via LIGHTDESK_GDRIVE_CLIENT_ID /
// LIGHTDESK_GDRIVE_CLIENT_SECRET.
var (
	DefaultClientID     = ""
	DefaultClientSecret = ""
)

type oauthToken struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Expiry       time.Time `json:"expiry"`
}

// ResolveCredentials returns effective OAuth credentials in priority order:
// user-configured values > LIGHTDESK_GDRIVE_* environment variables > built-in defaults.
func ResolveCredentials(id, secret string) (string, string) {
	id = strings.TrimSpace(id)
	secret = strings.TrimSpace(secret)
	if id != "" {
		return id, secret
	}
	if envID := strings.TrimSpace(os.Getenv("LIGHTDESK_GDRIVE_CLIENT_ID")); envID != "" {
		return envID, strings.TrimSpace(os.Getenv("LIGHTDESK_GDRIVE_CLIENT_SECRET"))
	}
	return strings.TrimSpace(DefaultClientID), strings.TrimSpace(DefaultClientSecret)
}

// HasDefaultCredentials reports whether built-in OAuth Desktop credentials are present.
func HasDefaultCredentials() bool {
	return strings.TrimSpace(DefaultClientID) != ""
}

func (p *Provider) ResolveCredentials(id, secret string) (string, string) {
	return ResolveCredentials(id, secret)
}

func (p *Provider) HasDefaultCredentials() bool {
	return HasDefaultCredentials()
}

func openBrowser(link string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", link).Run()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Run()
	default:
		return exec.Command("xdg-open", link).Run()
	}
}

func randomString() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (p *Provider) IsAuthenticated() bool {
	p.authMu.Lock()
	defer p.authMu.Unlock()
	p.loadTokenLocked(context.Background())
	return p.tokenUsableLocked() || (p.token.RefreshToken != "" && p.clientID != "")
}

func (p *Provider) tokenUsableLocked() bool {
	return p.token.AccessToken != "" && (p.token.Expiry.IsZero() || time.Until(p.token.Expiry) > 30*time.Second)
}

func (p *Provider) loadTokenLocked(ctx context.Context) {
	if !p.tokenLoaded {
		p.token = p.tokens.load(ctx)
		p.tokenLoaded = ctx.Err() == nil
	}
}

type callbackResult struct{ code, failure string }

func oauthCallbackHandler(state string, result chan<- callbackResult) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 {
			http.Error(w, "OAuth state 无效", http.StatusBadRequest)
			return
		}
		answer := callbackResult{code: q.Get("code"), failure: q.Get("error")}
		select {
		case result <- answer:
		default:
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if answer.failure != "" || answer.code == "" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, "Google Drive 授权未完成，请返回 Lightdesk。")
			return
		}
		fmt.Fprint(w, "已收到授权，请返回 Lightdesk。")
	})
	return mux
}

func (p *Provider) authorizationURL(clientID, redirect, state, verifier string) (string, error) {
	link, err := url.Parse(p.authURL)
	if err != nil {
		return "", err
	}
	challenge := sha256.Sum256([]byte(verifier))
	q := link.Query()
	for key, value := range map[string]string{
		"client_id": clientID, "redirect_uri": redirect, "response_type": "code", "scope": driveScope,
		"access_type": "offline", "prompt": "consent", "state": state,
		"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
	} {
		q.Set(key, value)
	}
	link.RawQuery = q.Encode()
	return link.String(), nil
}

func (p *Provider) Authenticate(ctx context.Context) (sync.AccountInfo, error) {
	p.authMu.Lock()
	id, secret, generation := p.clientID, p.clientSecret, p.authGeneration
	p.authMu.Unlock()
	if id == "" {
		return sync.AccountInfo{}, missingClientID()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return sync.AccountInfo{}, err
	}
	defer listener.Close()
	redirect := "http://" + listener.Addr().String() + "/oauth/callback"
	state, verifier := randomString(), randomString()
	result := make(chan callbackResult, 1)
	mux := oauthCallbackHandler(state, result)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	go server.Serve(listener)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if server.Shutdown(shutdownCtx) != nil {
			server.Close()
		}
	}()

	authURL, err := p.authorizationURL(id, redirect, state, verifier)
	if err != nil {
		return sync.AccountInfo{}, err
	}
	if err := p.openBrowser(authURL); err != nil {
		return sync.AccountInfo{}, err
	}

	var answer callbackResult
	select {
	case answer = <-result:
	case <-ctx.Done():
		return sync.AccountInfo{}, ctx.Err()
	}
	if answer.failure != "" || answer.code == "" {
		return sync.AccountInfo{}, errors.New("Google Drive 授权未完成")
	}
	token, err := p.exchangeToken(ctx, id, secret, url.Values{
		"grant_type": {"authorization_code"}, "code": {answer.code},
		"redirect_uri": {redirect}, "code_verifier": {verifier},
	})
	if err != nil {
		return sync.AccountInfo{}, err
	}

	p.authMu.Lock()
	if generation != p.authGeneration {
		p.authMu.Unlock()
		return sync.AccountInfo{}, errors.New("Google Drive 授权期间配置已变更，请重新登录")
	}
	err = p.tokens.save(ctx, token)
	if err == nil {
		p.token, p.tokenLoaded = token, true
		p.authGeneration++
	}
	p.authMu.Unlock()
	if err != nil {
		return sync.AccountInfo{}, err
	}
	return p.GetAccountInfo(ctx)
}

func (p *Provider) SignOut(ctx context.Context) error {
	p.authMu.Lock()
	defer p.authMu.Unlock()
	p.authGeneration++
	p.token, p.tokenLoaded = oauthToken{}, true
	return p.tokens.clear(ctx)
}

func missingClientID() error {
	return errors.New("请在同步设置中填写 Google Drive 桌面应用 OAuth Client ID，或设置 LIGHTDESK_GDRIVE_CLIENT_ID")
}

// rejected is the access token that received a 401, if any.
func (p *Provider) accessToken(ctx context.Context, rejected string) (string, error) {
	p.authMu.Lock()
	defer p.authMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	p.loadTokenLocked(ctx)
	if p.tokenUsableLocked() && p.token.AccessToken != rejected {
		return p.token.AccessToken, nil
	}
	if p.clientID == "" {
		return "", missingClientID()
	}
	if p.token.RefreshToken == "" {
		return "", errors.New("请先登录 Google Drive")
	}
	token, err := p.exchangeToken(ctx, p.clientID, p.clientSecret, url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {p.token.RefreshToken},
	})
	if err != nil {
		return "", err
	}
	if token.RefreshToken == "" {
		token.RefreshToken = p.token.RefreshToken
	}
	if err := p.tokens.save(ctx, token); err != nil {
		return "", err
	}
	p.token = token
	return token.AccessToken, nil
}

func (p *Provider) exchangeToken(ctx context.Context, id, secret string, values url.Values) (oauthToken, error) {
	values.Set("client_id", id)
	if secret != "" {
		values.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenURL, strings.NewReader(values.Encode()))
	if err != nil {
		return oauthToken{}, errors.New("Google OAuth token endpoint 无效")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.httpClient().Do(req)
	if err != nil {
		return oauthToken{}, requestError(ctx, "Google OAuth")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return oauthToken{}, fmt.Errorf("Google OAuth 返回 HTTP %d", resp.StatusCode)
	}
	var result struct {
		oauthToken
		ExpiresIn int64 `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || result.AccessToken == "" {
		return oauthToken{}, errors.New("Google OAuth 返回无效的凭证响应")
	}
	if result.ExpiresIn > 0 {
		result.Expiry = time.Now().Add(time.Duration(result.ExpiresIn) * time.Second)
	}
	return result.oauthToken, nil
}
