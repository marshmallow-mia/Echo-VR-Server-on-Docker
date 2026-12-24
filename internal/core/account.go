package core

import (
	"context"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
)

// SignInNote explains how servers sign in.
const SignInNote = "the servers register with your EchoVRCE host account: its Discord ID and its EchoVRCE password (not Discord's)"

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

// ForgetAccount removes the stored account. Running servers keep it until they
// are recreated.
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
