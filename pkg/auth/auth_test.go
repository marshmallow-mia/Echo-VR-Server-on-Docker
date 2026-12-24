package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLogin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/rpc/account/authenticate/password" || strings.Contains(r.URL.String(), "key") {
			t.Errorf("asked %s", r.URL)
		}
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch in["password"] {
		case "right":
			w.Write([]byte(`{"token":"e30.eyJ1c24iOiJob3N0In0.x","refresh_token":"r"}`))
		case "down":
			w.WriteHeader(http.StatusBadGateway)
		case "moved":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"code":16,"message":"authentication failed"}`))
		}
	}))
	defer srv.Close()
	c := Client{HTTPURI: srv.URL}
	login := func(pw string) (Session, error) {
		return c.Login(context.Background(), Account{"100000000000000001", pw})
	}
	if s, err := login("right"); err != nil || s.Username != "host" {
		t.Errorf("%+v %v", s, err)
	}
	if _, err := login("wrong"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("wrong password: %v", err)
	}
	// A backend that is down or moved says nothing about the account.
	for _, pw := range []string{"down", "moved"} {
		if _, err := login(pw); err == nil || errors.Is(err, ErrBadCredentials) || strings.Contains(err.Error(), pw+`"`) {
			t.Errorf("%s: %v", pw, err)
		}
	}
}

func TestUpstream(t *testing.T) {
	a := Account{"100000000000000001", "p&a ss=1"}
	for base, want := range map[string]string{
		"":                                "ws://g.echovrce.com:80/serverdb?discordid=100000000000000001&password=p%26a+ss%3D1",
		"ws://h/serverdb?api_key=k":       "ws://h/serverdb?api_key=k&discordid=100000000000000001&password=p%26a+ss%3D1",
		"ws://h/s?discordid=2&password=x": "ws://h/s?discordid=2&password=x",
	} {
		if got := a.Upstream(base); got != want {
			t.Errorf("%q: %s", base, got)
		}
	}
}

func TestValidate(t *testing.T) {
	if err := (Account{"100000000000000001", "x"}).Validate(); err != nil {
		t.Error(err)
	}
	for _, a := range []Account{{}, {"100000000000000001", ""}, {"", "x"}, {"marshmallow", "x"}, {"123", "x"}} {
		if a.Validate() == nil {
			t.Errorf("%+v accepted", a)
		}
	}
}
