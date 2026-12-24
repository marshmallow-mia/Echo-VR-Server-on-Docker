package core

import (
	"errors"
	"os"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/match"
)

// Match returns a server's current or last match, if it had one.
func (a *App) Match(name string) (match.Match, bool) {
	m, err := match.ReadMatch(a.Cfg.InstanceDir(name))
	return m, err == nil
}

// MatchHistory returns a server's finished matches, newest first.
func (a *App) MatchHistory(name string) ([]match.Summary, error) {
	h, err := match.ReadHistory(a.Cfg.InstanceDir(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return h.Matches, err
}

func (a *App) writeOwned(path string, b []byte) error {
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return err
	}
	return os.Chown(path, a.Cfg.UID, a.Cfg.UID)
}
