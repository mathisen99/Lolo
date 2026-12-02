package suno

import (
	"bytes"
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
	"path/filepath"
	"time"
)

func randomString() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Connect registers a public client and exchanges the browser callback for a renewable grant.
func Connect(ctx context.Context, show func(string)) error {
	path := AccountFile()
	if path == "" {
		return errors.New("cannot locate user configuration")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	callback := "http://" + ln.Addr().String() + "/callback"
	payload, _ := json.Marshal(map[string]any{
		"client_name": "Lolo IRC music", "redirect_uris": []string{callback},
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}, "scope": scopes,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", issuer+"/register/", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	r, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	var reg struct {
		ID string `json:"client_id"`
	}
	if r.StatusCode/100 != 2 || json.NewDecoder(r.Body).Decode(&reg) != nil || reg.ID == "" {
		return fmt.Errorf("Suno client registration returned HTTP %d", r.StatusCode)
	}
	state, verifier := randomString(), randomString()
	hash := sha256.Sum256([]byte(verifier))
	args := url.Values{
		"client_id": {reg.ID}, "redirect_uri": {callback}, "response_type": {"code"},
		"scope": {scopes}, "state": {state}, "resource": {Endpoint},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])},
	}
	result := make(chan error, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != ln.Addr().String() || subtle.ConstantTimeCompare([]byte(state), []byte(r.URL.Query().Get("state"))) != 1 {
			http.Error(w, "Invalid login state.", 400)
			return
		}
		code := r.URL.Query().Get("code")
		err := ErrSignIn
		if code != "" {
			var a account
			a, err = exchange(ctx, account{ClientID: reg.ID}, url.Values{"grant_type": {"authorization_code"}, "redirect_uri": {callback}, "code": {code}, "code_verifier": {verifier}})
			if err == nil {
				var unlock func()
				unlock, err = lockAccount(ctx, path)
				if err == nil {
					err = writeAccount(path, a)
					unlock()
				}
			}
		}
		if err == nil {
			fmt.Fprintln(w, "Suno is connected to Lolo. You can close this tab.")
		} else {
			http.Error(w, "Suno authorization did not complete.", 400)
		}
		select {
		case result <- err:
		default:
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			select {
			case result <- err:
			default:
			}
		}
	}()
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	show(issuer + "/authorize/?" + args.Encode())
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-result:
		return err
	}
}
