package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/hostcfg"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/echors"
)

// installed puts a fake installed runtime into a's store.
func installed(t *testing.T, a *App, in echors.Installed) {
	t.Helper()
	dir := filepath.Join(a.Cfg.StoreDir(), in.Tag)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(in)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Picking a version keeps the servers on it, as the launcher's picker does:
// it becomes current and the policy is pinned to it, so
// the next update check does not move them away.
func TestStayOnPinsWhatItPicks(t *testing.T) {
	cfg := hostcfg.New()
	cfg.DataDir = t.TempDir()
	cfg.Runtime.Channel = "beta"
	a := &App{Dir: t.TempDir(), Cfg: cfg, Secrets: hostcfg.Secrets{}}
	installed(t, a, echors.Installed{Tag: "v0.9.1"})
	installed(t, a, echors.Installed{Tag: "v0.9.0"})
	installed(t, a, echors.Installed{Tag: "v0.8.9", Bad: "canary failed"})
	if err := a.Store().Use("v0.9.1"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if err := a.StayOn(ctx, "v0.9.0"); err != nil {
		t.Fatal(err)
	}
	r := a.Cfg.Runtime
	if cur := a.Store().Current(); cur != "v0.9.0" || r.Channel != "pinned" || r.Pinned != "v0.9.0" {
		t.Fatalf("after StayOn: current %s, runtime %+v", cur, r)
	}
	saved, err := hostcfg.Load(a.Dir)
	if err != nil || saved.Runtime != r {
		t.Fatalf("saved %+v (%v), want %+v", saved.Runtime, err, r)
	}

	// A rollback stays too: back on 0.9.1, pinned to it.
	if tag, err := a.StayOnPrevious(ctx); err != nil || tag != "v0.9.1" {
		t.Fatalf("StayOnPrevious = %s, %v", tag, err)
	}
	if cur := a.Store().Current(); cur != "v0.9.1" || a.Cfg.Runtime.Pinned != "v0.9.1" {
		t.Fatalf("after rollback: current %s, pinned %s", cur, a.Cfg.Runtime.Pinned)
	}

	// A version whose rollout failed is refused, and nothing changes.
	if err := a.StayOn(ctx, "v0.8.9"); err == nil {
		t.Fatal("StayOn took a version marked bad")
	}
	if cur := a.Store().Current(); cur != "v0.9.1" || a.Cfg.Runtime.Pinned != "v0.9.1" {
		t.Fatalf("after a refused pick: current %s, pinned %s", cur, a.Cfg.Runtime.Pinned)
	}
}
