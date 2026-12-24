// Package auth signs game servers in to EchoVRCE: each with a code the host
// approves on echovrce.com (Linked), or all with the host account's Discord ID
// and EchoVRCE password (Account).
package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// EchoVRCE's public backend.
const (
	DefaultHTTPURI  = "https://g.echovrce.com"
	DefaultUpstream = "ws://g.echovrce.com:80/serverdb"
	// oldHTTPURI was the address until EchoVRCE moved to new servers in
	// December 2026. Settings of 2.x can still name it; nothing answers there.
	oldHTTPURI = "https://g.echovrce.com:7350"
)

var (
	// ErrBadCredentials means EchoVRCE refused the Discord ID and password.
	ErrBadCredentials = errors.New("EchoVRCE did not accept the Discord ID and password (the password is the EchoVRCE account's, not Discord's)")
	// ErrNoAccount means the Discord ID or the password is missing.
	ErrNoAccount = errors.New("the EchoVRCE password needs its account's Discord ID too, and the other way round")
)

// Account is an EchoVRCE account servers register with by password.
type Account struct {
	DiscordID string
	Password  string
}

// Complete reports whether there is all it takes to sign in.
func (a Account) Complete() bool { return a.DiscordID != "" && a.Password != "" }

// Validate checks the account's form, not whether EchoVRCE takes it.
func (a Account) Validate() error {
	if a.DiscordID == "" || a.Password == "" {
		return ErrNoAccount
	}
	return ValidDiscordID(a.DiscordID)
}

// ValidDiscordID checks that id looks like a Discord user ID.
func ValidDiscordID(id string) error {
	if len(id) < 17 || len(id) > 20 || strings.Trim(id, "0123456789") != "" {
		return errors.New("a Discord ID is a number of 17 to 20 digits (Discord: Developer Mode on, then Copy User ID)")
	}
	return nil
}

// Upstream is the address Echo-RS registers at with this account: base, or
// EchoVRCE's when base is empty. It holds the password: give it to Echo-RS in
// its environment, never as an argument, and never log it.
func (a Account) Upstream(base string) string {
	if base == "" {
		base = DefaultUpstream
	}
	u, query, _ := strings.Cut(base, "?")
	q, err := url.ParseQuery(query)
	if err != nil || q.Get("discordid") != "" {
		return base // names its own account
	}
	q.Set("discordid", a.DiscordID)
	q.Set("password", a.Password)
	return u + "?" + q.Encode()
}

// Client asks the backend about an account.
type Client struct {
	HTTPURI string // default DefaultHTTPURI
	HTTP    *http.Client
}

func (c *Client) base() string {
	base := strings.TrimRight(c.HTTPURI, "/")
	if base == "" || base == oldHTTPURI {
		return DefaultHTTPURI
	}
	return base
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// Custom reports whether the client asks another backend than EchoVRCE's, and
// that one's address.
func (c *Client) Custom() (string, bool) { return c.base(), c.base() != DefaultHTTPURI }

// Session is a signed-in operator.
type Session struct {
	Username string
}

// Login checks a Discord ID and password; ErrBadCredentials when EchoVRCE
// refuses them. Another error says nothing about the account.
func (c *Client) Login(ctx context.Context, a Account) (Session, error) {
	b, err := json.Marshal(map[string]string{"discord_id": a.DiscordID, "password": a.Password})
	if err != nil {
		return Session{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+"/v2/rpc/account/authenticate/password?unwrap", bytes.NewReader(b))
	if err != nil {
		return Session{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return Session{}, fmt.Errorf("EchoVRCE can't be reached: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var res struct {
		Token   string `json:"token"`
		Access  string `json:"access_token"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &res)
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return Session{}, ErrBadCredentials
	case resp.StatusCode != http.StatusOK:
		return Session{}, fmt.Errorf("EchoVRCE could not check the account: %s %s", resp.Status, res.Message)
	}
	if res.Token == "" {
		res.Token = res.Access
	}
	if res.Token == "" {
		return Session{}, errors.New("EchoVRCE could not check the account: its answer has no session")
	}
	return Session{Username: readClaims(res.Token).USN}, nil
}
