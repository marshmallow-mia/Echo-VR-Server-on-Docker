// Package auth signs a game server in to EchoVRCE: it asks for a code the host
// approves at echovrce.com/device and keeps the sign-in in the account file
// Echo-RS reads (--account-file).
package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EchoVRCE's public backend.
const (
	DefaultHTTPURI = "https://g.echovrce.com:7350"
	// DefaultHTTPKey is the backend's public HTTP key, as echovrce.com
	// publishes it.
	DefaultHTTPKey = "1c65a082-6712-4a02-8c6d-23d5c32f7409"
)

// Client calls Nakama RPCs.
type Client struct {
	HTTPURI string // e.g. https://g.echovrce.com:7350
	HTTPKey string
	HTTP    *http.Client
}

// Session is a signed-in operator.
type Session struct {
	Token        string
	RefreshToken string
	UserID       string
	Username     string
	Expires      time.Time
	// DiscordID is set when the token carries it (device-link tokens do).
	DiscordID string
}

func sessionFromToken(token, refresh string) (Session, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Session{}, errors.New("backend returned a malformed token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return Session{}, fmt.Errorf("token payload: %w", err)
	}
	var claims struct {
		UID string `json:"uid"`
		USN string `json:"usn"`
		Exp int64  `json:"exp"`
		VRS struct {
			DiscordID string `json:"did"`
		} `json:"vrs"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return Session{}, fmt.Errorf("token claims: %w", err)
	}
	s := Session{Token: token, RefreshToken: refresh, UserID: claims.UID, Username: claims.USN, Expires: time.Unix(claims.Exp, 0), DiscordID: claims.VRS.DiscordID}
	return s, nil
}

// DeviceCode is a pending echovrce.com/device link.
type DeviceCode struct {
	Code    string
	Expires time.Time
}

// URL is the page the operator opens to approve the code.
func (d DeviceCode) URL() string {
	return "https://echovrce.com/device?code=" + url.QueryEscape(d.Code)
}

// RequestDevice starts a device link. Codes are valid for about five minutes.
func (c *Client) RequestDevice(ctx context.Context) (DeviceCode, error) {
	var res struct {
		Code      string `json:"code"`
		ExpiresIn int    `json:"expires_in"`
	}
	if _, err := c.rpc(ctx, "device/auth/request", "", struct{}{}, &res); err != nil {
		return DeviceCode{}, err
	}
	if res.Code == "" {
		return DeviceCode{}, errors.New("backend returned no device code")
	}
	return DeviceCode{Code: res.Code, Expires: time.Now().Add(time.Duration(res.ExpiresIn) * time.Second)}, nil
}

// Linked is the result of an approved device link.
type Linked struct {
	Session        Session
	RefreshExpires time.Time
}

// ErrDeviceExpired means the code was not approved in time.
var ErrDeviceExpired = errors.New("the device code expired before it was approved")

// WaitDevice polls until the code is approved, expires, or ctx ends.
func (c *Client) WaitDevice(ctx context.Context, code DeviceCode, every time.Duration) (Linked, error) {
	if every == 0 {
		every = 3 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		var res struct {
			Status                string `json:"status"`
			AccessToken           string `json:"access_token"`
			RefreshToken          string `json:"refresh_token"`
			RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
		}
		if _, err := c.rpc(ctx, "device/auth/poll", "", map[string]string{"code": code.Code}, &res); err != nil {
			return Linked{}, err
		}
		switch res.Status {
		case "verified":
			s, err := sessionFromToken(res.AccessToken, res.RefreshToken)
			if err != nil {
				return Linked{}, err
			}
			return Linked{Session: s, RefreshExpires: time.Now().Add(time.Duration(res.RefreshTokenExpiresIn) * time.Second)}, nil
		case "expired":
			return Linked{}, ErrDeviceExpired
		}
		select {
		case <-ctx.Done():
			return Linked{}, ctx.Err()
		case <-t.C:
		}
	}
}

// DiscordID returns the signed-in account's Discord user ID (its Nakama
// custom ID on EchoVRCE).
func (c *Client) DiscordID(ctx context.Context, s Session) (string, error) {
	if s.DiscordID != "" {
		return s.DiscordID, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.HTTPURI, "/")+"/v2/account", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("backend account: %s", resp.Status)
	}
	var acc struct {
		CustomID string `json:"custom_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&acc); err != nil {
		return "", err
	}
	if acc.CustomID == "" || strings.Trim(acc.CustomID, "0123456789") != "" {
		return "", errors.New("the backend account has no Discord ID")
	}
	return acc.CustomID, nil
}

// AccountFile is a server's sign-in in its home directory. Echo-RS replaces the
// refresh token in it at every renewal and the old one stops working, so no
// two servers can share one.
const AccountFile = "account.json"

// Account is what the account file holds. Only RefreshToken is secret.
type Account struct {
	RefreshToken string `json:"refresh_token"`
	DiscordID    string `json:"discord_id"`
	Username     string `json:"username"`
	// API and HTTPKey override the public backend.
	API     string `json:"api,omitempty"`
	HTTPKey string `json:"http_key,omitempty"`
}

// ReadAccount loads the account file of a server's home directory.
func ReadAccount(home string) (Account, error) {
	var a Account
	b, err := os.ReadFile(filepath.Join(home, AccountFile))
	if err != nil {
		return a, err
	}
	err = json.Unmarshal(b, &a)
	return a, err
}

// WriteAccount stores a in a server's home directory, readable by its owner only.
func WriteAccount(home string, a Account) error {
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(home, AccountFile)
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SignedIn reports whether a server's home directory holds a sign-in.
func SignedIn(home string) bool {
	a, err := ReadAccount(home)
	return err == nil && a.RefreshToken != ""
}

// Forget drops a server's sign-in, so it asks for a new code at its next
// start. The file stays, empty: that also keeps a sign-in nEVR left behind
// from being taken over again.
func Forget(home string) error { return WriteAccount(home, Account{}) }

// nevrCredentials are where nEVR's game servers kept their sign-in, below the
// home directory: 6.x in the Wine prefix, 5.x in _local.
var nevrCredentials = []string{
	".wine/drive_c/users/container/AppData/Local/nevr/echovr/.credentials.json",
	"root/_local/.credentials.json",
}

// FromNevr returns the sign-in a nEVR server left in home. It is the same kind
// (a device code approved at echovrce.com), so the host needn't approve the
// server again.
func FromNevr(home string) (Account, bool) {
	for _, p := range nevrCredentials {
		b, err := os.ReadFile(filepath.Join(home, p))
		if err != nil {
			continue
		}
		var a Account
		if json.Unmarshal(b, &a) == nil && a.RefreshToken != "" {
			return Account{RefreshToken: a.RefreshToken, DiscordID: a.DiscordID, Username: a.Username}, true
		}
	}
	return Account{}, false
}

// rpc posts body to /v2/rpc/<id>. With a bearer token the http_key is left out.
func (c *Client) rpc(ctx context.Context, id, bearer string, body, out any) (int, error) {
	if c.HTTPURI == "" {
		return 0, errors.New("no backend HTTP URI configured")
	}
	q := url.Values{}
	if bearer == "" {
		key := c.HTTPKey
		if key == "" {
			key = DefaultHTTPKey
		}
		q.Set("http_key", key)
	}
	u := strings.TrimRight(c.HTTPURI, "/") + "/v2/rpc/" + id + "?" + q.Encode()
	if q.Encode() == "" {
		u += "unwrap"
	} else {
		u += "&unwrap"
	}
	b, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		return resp.StatusCode, fmt.Errorf("backend RPC %s: %s %s", id, resp.Status, e.Message)
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, fmt.Errorf("backend RPC %s: %w", id, err)
		}
	}
	return resp.StatusCode, nil
}
