package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A code is asked about until it is approved, also when EchoVRCE doesn't answer
// in between.
func TestCode(t *testing.T) {
	tok := "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"usn":"host","vrs":{"did":"100000000000000001"}}`)) + ".x"
	polls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/rpc/device/auth/request", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"code":"AJ52","expires_in":300}`))
	})
	mux.HandleFunc("/v2/rpc/device/auth/poll", func(w http.ResponseWriter, _ *http.Request) {
		switch polls++; polls {
		case 1:
			w.Write([]byte(`{"status":"pending"}`))
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		case 3:
			w.Write([]byte(`{"status":"verified","access_token":"` + tok + `","refresh_token":"r"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, ctx := &Client{HTTPURI: srv.URL}, context.Background()
	code, err := c.RequestCode(ctx)
	if err != nil || code.URL() != "https://echovrce.com/login/device?code=AJ52" {
		t.Fatalf("%+v %v", code, err)
	}
	l, err := c.WaitApproved(ctx, code, time.Millisecond)
	if err != nil || l != (Linked{RefreshToken: "r", DiscordID: "100000000000000001", Username: "host"}) {
		t.Errorf("%+v %v", l, err)
	}
	if _, err := c.WaitApproved(ctx, code, time.Millisecond); !errors.Is(err, ErrCodeExpired) {
		t.Errorf("a code EchoVRCE no longer knows: %v", err)
	}
	code.Expires = time.Now()
	if _, err := c.WaitApproved(ctx, code, time.Millisecond); !errors.Is(err, ErrCodeExpired) {
		t.Errorf("an old code: %v", err)
	}
}

func TestLinkedFile(t *testing.T) {
	home := t.TempDir()
	if err := WriteLinked(home, Linked{RefreshToken: "r", Username: "host"}); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(filepath.Join(home, LinkedFile))
	if l, err := ReadLinked(home); err != nil || l.RefreshToken != "r" || fi.Mode().Perm() != 0o600 {
		t.Errorf("%+v %v mode %v", l, err, fi.Mode())
	}
	if err := Unlink(home); err != nil {
		t.Fatal(err)
	}
	if l, err := ReadLinked(home); err != nil || l.RefreshToken != "" {
		t.Errorf("still signed in: %v", err)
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
		os.WriteFile(file, []byte(`{"access_token":"a","refresh_token":"r-9","username":"host"}`), 0o600)
		if l, ok := FromNevr(home); !ok || l.RefreshToken != "r-9" || l.Username != "host" {
			t.Errorf("%s: %+v %v", p, l, ok)
		}
	}
}
