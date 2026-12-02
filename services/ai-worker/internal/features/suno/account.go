// Package suno connects Lolo's worker to the owner's authorized Suno MCP account.
package suno

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const Endpoint = "https://api.suno.com/mcp"
const issuer = "https://studio-api-prod.suno.com/api/v2/external/oauth"
const scopes = "api:v0 credits:spend library:read library:write profile:read offline_access"

var httpClient = &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var ErrSignIn = errors.New("suno_sign_in_required")

type account struct {
	ClientID string
	Access   string
	Refresh  string
	Expires  time.Time
}

func AccountFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "lolo", "suno", "account.json")
}

func Connected() bool {
	info, err := os.Stat(AccountFile())
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0
}

func writeAccount(path string, a account) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".account-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(a)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// Both network workers share one account. Serialize refreshes including token rotation.
func lockAccount(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func exchange(ctx context.Context, a account, form url.Values) (account, error) {
	form.Set("client_id", a.ClientID)
	form.Set("resource", Endpoint)
	req, err := http.NewRequestWithContext(ctx, "POST", issuer+"/token/", strings.NewReader(form.Encode()))
	if err != nil {
		return a, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r, err := httpClient.Do(req)
	if err != nil {
		return a, errors.New("suno_token_service_unavailable")
	}
	defer r.Body.Close()
	if r.StatusCode == 400 || r.StatusCode == 401 {
		return a, ErrSignIn
	}
	if r.StatusCode != 200 {
		return a, errors.New("suno_token_service_unavailable")
	}
	var t struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int    `json:"expires_in"`
	}
	if json.NewDecoder(r.Body).Decode(&t) != nil || t.Access == "" || t.Expires <= 0 {
		return a, errors.New("suno_invalid_token_response")
	}
	a.Access = t.Access
	if t.Refresh != "" {
		a.Refresh = t.Refresh
	}
	a.Expires = time.Now().Add(time.Duration(t.Expires) * time.Second)
	return a, nil
}

func accessToken(ctx context.Context) (string, error) {
	path := AccountFile()
	if !Connected() {
		return "", ErrSignIn
	}
	unlock, err := lockAccount(ctx, path)
	if err != nil {
		return "", err
	}
	defer unlock()
	b, err := os.ReadFile(path)
	var a account
	if err != nil || json.Unmarshal(b, &a) != nil || a.ClientID == "" {
		return "", ErrSignIn
	}
	if a.Access != "" && time.Until(a.Expires) > time.Minute {
		return a.Access, nil
	}
	if a.Refresh == "" {
		return "", ErrSignIn
	}
	a, err = exchange(ctx, a, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.Refresh}})
	if err != nil {
		return "", err
	}
	if err = writeAccount(path, a); err != nil {
		return "", errors.New("suno_account_save_failed")
	}
	return a.Access, nil
}
