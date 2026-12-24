package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
)

// SignInNote explains how servers sign in.
const SignInNote = "each server shows a link the first time it starts; open it, sign in with your EchoVRCE host account and approve the server. It stays signed in. With the account's Discord ID and EchoVRCE password instead, all servers register without a link"

// SignIn is a server's own sign-in as the host sees it.
type SignIn struct {
	Server    string `json:"server"`
	SignedIn  bool   `json:"signed_in"`
	Username  string `json:"username,omitempty"`
	DiscordID string `json:"discord_id,omitempty"`
	URL       string `json:"approve_url,omitempty"` // while it waits for its approval
}

// Text says how the sign-in stands.
func (s SignIn) Text() string {
	switch {
	case s.SignedIn && s.Username != "":
		return "signed in as " + s.Username
	case s.SignedIn:
		return "signed in"
	case s.URL != "":
		return "approve at " + s.URL
	}
	return "not signed in; start it to get its link"
}

// SignIns lists the servers' own sign-ins. They are not used while a password
// is stored.
func (a *App) SignIns(ctx context.Context) ([]SignIn, error) {
	servers, err := a.Servers(ctx)
	if err != nil {
		return nil, err
	}
	var out []SignIn
	for _, s := range servers {
		if _, ok := a.Cfg.Instance(s.Instance.Name); !ok {
			continue
		}
		in := SignIn{Server: s.Instance.Name}
		if l, err := auth.ReadLinked(a.Cfg.InstanceDir(s.Instance.Name)); err == nil && l.RefreshToken != "" {
			in.SignedIn, in.Username, in.DiscordID = true, l.Username, l.DiscordID
		} else if s.Running() && s.Status != nil {
			in.URL = s.Status.SignInURL
		}
		out = append(out, in)
	}
	return out, nil
}

// SignOut makes a server forget its own sign-in; it asks for a new approval at
// once when it runs, else at its next start.
func (a *App) SignOut(ctx context.Context, name string) error {
	if a.Secrets.Account().Password != "" {
		return errors.New("the servers sign in with the stored Discord ID and password; remove them with: evr-docker account forget")
	}
	s, err := a.Server(ctx, name)
	if err != nil {
		return err
	}
	dir := a.Cfg.InstanceDir(name)
	if s.Running() {
		return a.writeOwned(filepath.Join(dir, "control"), []byte("sign-out\n"))
	}
	if err := a.prepareInstanceDir(name); err != nil {
		return err
	}
	if err := auth.Unlink(dir); err != nil {
		return err
	}
	if err := os.Chown(filepath.Join(dir, auth.LinkedFile), a.Cfg.UID, a.Cfg.UID); err != nil && os.Geteuid() == 0 {
		return err
	}
	return nil
}

// SetAccount checks a Discord ID and password with EchoVRCE, stores them only
// when it takes them, and gives them to the servers. It returns the account's
// name.
func (a *App) SetAccount(ctx context.Context, acc auth.Account, say func(string)) (string, error) {
	name, err := CheckAccount(ctx, acc)
	if err != nil {
		return "", err
	}
	a.Secrets.SetAccount(acc)
	if err := a.Secrets.Save(a.Dir); err != nil {
		return name, err
	}
	say("signed in as " + name)
	_, err = a.Apply(ctx, false, say)
	return name, err
}

// ForgetAccount removes the stored account, so that each server signs in with a
// link. Running servers keep it until they are recreated.
func (a *App) ForgetAccount() error {
	a.Secrets.SetAccount(auth.Account{})
	return a.Secrets.Save(a.Dir)
}

// CheckAccount asks EchoVRCE whether it takes acc and returns its name.
func CheckAccount(ctx context.Context, acc auth.Account) (string, error) {
	if err := acc.Validate(); err != nil {
		return "", err
	}
	s, err := (&auth.Client{}).Login(ctx, acc)
	return s.Username, err
}
