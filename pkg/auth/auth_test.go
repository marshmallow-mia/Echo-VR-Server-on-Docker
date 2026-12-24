package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fakeToken(uid string, memberships map[string]int) string {
	m, _ := json.Marshal(memberships)
	claims, _ := json.Marshal(map[string]any{"uid": uid, "usn": "operator", "exp": time.Now().Add(time.Hour).Unix(), "vrs": map[string]any{"memberships": string(m)}})
	return "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
}

func fakeNakama(t *testing.T) *httptest.Server {
	t.Helper()
	polls := 0
	tok := fakeToken("u-1", map[string]int{"g-host": 27, "g-member": 1, "g-suspended": 8 | 32})
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/rpc/device/auth/request", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":"AJ52","expires_in":300}`))
	})
	mux.HandleFunc("/v2/rpc/device/auth/poll", func(w http.ResponseWriter, r *http.Request) {
		if polls++; polls < 2 {
			w.Write([]byte(`{"status":"pending"}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "verified", "access_token": tok, "refresh_token": "r-2", "refresh_token_expires_in": 2592000})
	})
	mux.HandleFunc("/v2/account", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"custom_id":"467052168843624470","user":{"username":"operator"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestDeviceLink(t *testing.T) {
	c := &Client{HTTPURI: fakeNakama(t).URL, HTTPKey: "key"}
	code, err := c.RequestDevice(context.Background())
	if err != nil || code.URL() != "https://echovrce.com/device?code=AJ52" {
		t.Fatalf("%+v %v", code, err)
	}
	linked, err := c.WaitDevice(context.Background(), code, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := c.DiscordID(context.Background(), linked.Session); err != nil || id != "467052168843624470" {
		t.Errorf("Discord ID %q %v", id, err)
	}
	home := t.TempDir()
	if err := WriteAccount(home, Account{RefreshToken: linked.Session.RefreshToken, Username: linked.Session.Username}); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(filepath.Join(home, AccountFile))
	if a, err := ReadAccount(home); err != nil || a.RefreshToken != "r-2" || a.Username != "operator" || fi.Mode().Perm() != 0o600 {
		t.Errorf("account %+v %v mode %v", a, err, fi.Mode())
	}
	if err := Forget(home); err != nil || SignedIn(home) {
		t.Errorf("still signed in after Forget (%v)", err)
	}
}

// The sign-in a nEVR server kept is found in both places it used.
func TestFromNevr(t *testing.T) {
	for _, p := range nevrCredentials {
		home := t.TempDir()
		if _, ok := FromNevr(home); ok {
			t.Error("a sign-in in an empty directory")
		}
		file := filepath.Join(home, p)
		os.MkdirAll(filepath.Dir(file), 0o755)
		os.WriteFile(file, []byte(`{"access_token":"a","refresh_token":"r-9","username":"operator","user_id":"u-1"}`), 0o600)
		if a, ok := FromNevr(home); !ok || a.RefreshToken != "r-9" || a.Username != "operator" {
			t.Errorf("%s: %+v %v", p, a, ok)
		}
	}
}
