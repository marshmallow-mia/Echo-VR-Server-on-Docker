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

// Code is a sign-in code waiting for the host's approval on echovrce.com.
type Code struct {
	Code    string
	Expires time.Time
}

// URL is the page the host opens to approve the code.
func (c Code) URL() string {
	return "https://echovrce.com/login/device?code=" + url.QueryEscape(c.Code)
}

// ErrCodeExpired means the code was not approved in time.
var ErrCodeExpired = errors.New("the sign-in code ran out before it was approved")

// RequestCode asks EchoVRCE for a sign-in code. It is valid for about five minutes.
func (c *Client) RequestCode(ctx context.Context) (Code, error) {
	var res struct {
		Code      string `json:"code"`
		ExpiresIn int    `json:"expires_in"`
	}
	if _, err := c.device(ctx, "request", struct{}{}, &res); err != nil {
		return Code{}, err
	}
	if res.Code == "" {
		return Code{}, errors.New("EchoVRCE's answer has no sign-in code")
	}
	if res.ExpiresIn <= 0 {
		res.ExpiresIn = 300
	}
	return Code{Code: res.Code, Expires: time.Now().Add(time.Duration(res.ExpiresIn) * time.Second)}, nil
}

// WaitApproved asks until the host approved the code, it ran out
// (ErrCodeExpired), or ctx ends. EchoVRCE not answering in between is not the
// code's fault: it asks again.
func (c *Client) WaitApproved(ctx context.Context, code Code, every time.Duration) (Linked, error) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return Linked{}, ctx.Err()
		case <-t.C:
		}
		if time.Now().After(code.Expires) {
			return Linked{}, ErrCodeExpired
		}
		var res struct {
			Status  string `json:"status"`
			Token   string `json:"token"`
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
		}
		status, err := c.device(ctx, "poll", map[string]string{"code": code.Code}, &res)
		switch {
		case status == 0 || status >= 500 || status == http.StatusTooManyRequests:
			continue
		case status == http.StatusNotFound || status == http.StatusGone || res.Status == "expired":
			return Linked{}, ErrCodeExpired
		case err != nil:
			return Linked{}, err
		case res.Refresh != "":
			if res.Token == "" {
				res.Token = res.Access
			}
			cl := readClaims(res.Token)
			return Linked{RefreshToken: res.Refresh, DiscordID: cl.VRS.DiscordID, Username: cl.USN}, nil
		}
	}
}

// device calls one of EchoVRCE's sign-in code routes. The HTTP status is 0 when
// there was no answer.
func (c *Client) device(ctx context.Context, call string, body, out any) (int, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+"/v2/rpc/device/auth/"+call+"?unwrap", bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return 0, fmt.Errorf("EchoVRCE can't be reached: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		return resp.StatusCode, fmt.Errorf("EchoVRCE's sign-in answered %s %s", resp.Status, e.Message)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return resp.StatusCode, fmt.Errorf("EchoVRCE's sign-in answer can't be read: %w", err)
	}
	return resp.StatusCode, nil
}

type claims struct {
	USN string `json:"usn"`
	VRS struct {
		DiscordID string `json:"did"`
	} `json:"vrs"`
}

// readClaims reads whose session a token is; empty when it doesn't say.
func readClaims(token string) (c claims) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return c
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err == nil {
		_ = json.Unmarshal(payload, &c)
	}
	return c
}

// LinkedFile is a server's own sign-in in its home directory. Echo-RS replaces
// the refresh token in it at every renewal, so no two servers can share one.
const LinkedFile = "account.json"

// Linked is what the file holds. Only RefreshToken is secret.
type Linked struct {
	RefreshToken string `json:"refresh_token"`
	DiscordID    string `json:"discord_id"`
	Username     string `json:"username"`
	// API and HTTPKey name another backend than EchoVRCE's.
	API     string `json:"api,omitempty"`
	HTTPKey string `json:"http_key,omitempty"`
}

// ReadLinked loads the sign-in from a server's home directory.
func ReadLinked(home string) (Linked, error) {
	var l Linked
	b, err := os.ReadFile(filepath.Join(home, LinkedFile))
	if err != nil {
		return l, err
	}
	err = json.Unmarshal(b, &l)
	return l, err
}

// WriteLinked stores l in a server's home directory, readable by its owner only.
func WriteLinked(home string, l Linked) error {
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(home, LinkedFile)
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Unlink drops a server's sign-in, so it asks for a new code at its next start.
// The file stays, empty: that also keeps a sign-in nEVR left behind from being
// taken over again.
func Unlink(home string) error { return WriteLinked(home, Linked{}) }

// nevrCredentials are where nEVR's game servers kept their sign-in, below the
// home directory: 6.x in the Wine prefix, 5.x in _local.
var nevrCredentials = []string{
	".wine/drive_c/users/container/AppData/Local/nevr/echovr/.credentials.json",
	"root/_local/.credentials.json",
}

// FromNevr returns the sign-in a nEVR server left in home. It is of the same
// kind, so the host may not have to approve the server again.
func FromNevr(home string) (Linked, bool) {
	for _, p := range nevrCredentials {
		b, err := os.ReadFile(filepath.Join(home, p))
		if err != nil {
			continue
		}
		var l Linked
		if json.Unmarshal(b, &l) == nil && l.RefreshToken != "" {
			return Linked{RefreshToken: l.RefreshToken, DiscordID: l.DiscordID, Username: l.Username}, true
		}
	}
	return Linked{}, false
}
