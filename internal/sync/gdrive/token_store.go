package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const keychainService = "local.a7c-browser.gdrive"

type tokenStore struct {
	file     string
	keychain bool
}

func (s tokenStore) load(ctx context.Context) oauthToken {
	var token oauthToken
	if s.keychain {
		data, err := exec.CommandContext(ctx, "security", "find-generic-password", "-s", keychainService, "-a", "oauth", "-w").Output()
		if err == nil {
			_ = json.Unmarshal(data, &token)
		}
	}
	// A fallback file remains only when a more recent keychain write could not be completed.
	if data, err := os.ReadFile(s.file); err == nil {
		var fallback oauthToken
		if json.Unmarshal(data, &fallback) == nil && (fallback.AccessToken != "" || fallback.RefreshToken != "") {
			return fallback
		}
	}
	return token
}

func (s tokenStore) save(ctx context.Context, token oauthToken) error {
	data, err := json.Marshal(token)
	if err != nil {
		return err
	}
	if s.keychain {
		// Feed the security shell over stdin to keep the credential out of its process arguments.
		command := exec.CommandContext(ctx, "security", "-i")
		escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(string(data))
		command.Stdin = strings.NewReader("add-generic-password -U -s " + keychainService + " -a oauth -w \"" + escaped + "\"\n")
		if command.Run() == nil && s.keychainMatches(ctx, token) {
			return s.removeFile()
		}
	}
	return s.writeFile(data)
}

func (s tokenStore) keychainMatches(ctx context.Context, token oauthToken) bool {
	data, err := exec.CommandContext(ctx, "security", "find-generic-password", "-s", keychainService, "-a", "oauth", "-w").Output()
	var stored oauthToken
	return err == nil && json.Unmarshal(data, &stored) == nil &&
		token.AccessToken == stored.AccessToken && token.RefreshToken == stored.RefreshToken && token.Expiry.Equal(stored.Expiry)
}

func (s tokenStore) writeFile(data []byte) error {
	if s.file == "" {
		return errors.New("未配置 Google Drive 凭证文件")
	}
	dir := filepath.Dir(s.file)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".gdrive-token-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.file)
}

func (s tokenStore) removeFile() error {
	if s.file == "" {
		return nil
	}
	if err := os.Remove(s.file); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s tokenStore) removeKeychain(ctx context.Context) error {
	if !s.keychain {
		return nil
	}
	command := exec.CommandContext(ctx, "security", "delete-generic-password", "-s", keychainService, "-a", "oauth")
	if err := command.Run(); err != nil {
		var exitErr *exec.ExitError
		// security returns errSecItemNotFound (-25300) as an eight-bit exit status.
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 44 {
			return nil
		}
		if !errors.Is(err, exec.ErrNotFound) && !errors.Is(err, os.ErrNotExist) {
			return errors.New("无法删除钥匙串中的 Google Drive 凭证")
		}
	}
	return nil
}

func (s tokenStore) clear(ctx context.Context) error {
	return errors.Join(s.removeKeychain(ctx), s.removeFile())
}

func newTokenStore(opts Options) tokenStore {
	return tokenStore{file: opts.TokenFile, keychain: opts.UseKeychain && runtime.GOOS == "darwin"}
}
