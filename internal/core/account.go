package core

import (
	"context"
	"os"
	"path/filepath"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
)

// SignInNote explains how servers sign in.
const SignInNote = "each server prints a link the first time it starts; open it and approve the server with your EchoVRCE host account. It keeps the sign-in, and one that ran nEVR takes its old one over"

// SignIn is a server's sign-in as the host sees it.
type SignIn struct {
	Server    string `json:"server"`
	SignedIn  bool   `json:"signed_in"`
	Username  string `json:"username,omitempty"`
	DiscordID string `json:"discord_id,omitempty"`
	URL       string `json:"approve_url,omitempty"` // while it waits for its approval
}

// SignIns lists the servers' sign-ins.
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
		if acc, err := auth.ReadAccount(a.Cfg.InstanceDir(s.Instance.Name)); err == nil && acc.RefreshToken != "" {
			in.SignedIn, in.Username, in.DiscordID = true, acc.Username, acc.DiscordID
		} else if s.Running() && s.Status != nil {
			in.URL = s.Status.SignInURL
		}
		out = append(out, in)
	}
	return out, nil
}

// SignOut makes a server forget its sign-in; it asks for a new approval at
// once when it runs, else at its next start.
func (a *App) SignOut(ctx context.Context, name string) error {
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
	if err := auth.Forget(dir); err != nil {
		return err
	}
	if err := os.Chown(filepath.Join(dir, auth.AccountFile), a.Cfg.UID, a.Cfg.UID); err != nil && os.Geteuid() == 0 {
		return err
	}
	return nil
}
