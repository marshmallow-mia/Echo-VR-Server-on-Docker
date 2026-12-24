package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/echors"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/status"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/update"
)

// RuntimeInfo combines upstream releases with what is installed.
type RuntimeInfo struct {
	Tag       string
	Installed bool
	Current   bool
	Previous  bool
	Bad       string
	Blocked   string
	Remote    *echors.Release
}

// Runtimes lists installed and available Echo-RS versions. Offline it
// still returns the installed ones together with the error.
func (a *App) Runtimes(ctx context.Context) ([]RuntimeInfo, error) {
	st := a.Store()
	installed, _ := st.List()
	cur, prev := st.Current(), st.Previous()
	byTag := map[string]*RuntimeInfo{}
	var order []string
	add := func(tag string) *RuntimeInfo {
		if r, ok := byTag[tag]; ok {
			return r
		}
		r := &RuntimeInfo{Tag: tag, Current: tag == cur, Previous: tag == prev}
		byTag[tag] = r
		order = append(order, tag)
		return r
	}
	rels, err := (&echors.Client{}).List(ctx)
	for i := range rels {
		r := add(rels[i].Tag)
		r.Remote = &rels[i]
		r.Blocked = rels[i].Blocked
	}
	for _, in := range installed {
		r := add(in.Tag)
		r.Installed, r.Bad = true, in.Bad
	}
	out := make([]RuntimeInfo, 0, len(order))
	for _, t := range order {
		out = append(out, *byTag[t])
	}
	return out, err
}

// Target returns the release the runtime policy wants: the one its
// channel names, or the pinned one.
func (a *App) Target(ctx context.Context) (echors.Release, error) {
	return (&update.Updater{}).Target(ctx, a.Policy())
}

// Policy is the runtime policy of the host config.
func (a *App) Policy() update.Policy {
	return update.Policy{Channel: a.Cfg.Runtime.Channel, Pinned: a.Cfg.Runtime.Pinned}
}

// InstallRuntime installs tag (or the policy target when tag is empty) and,
// with use, makes it current.
func (a *App) InstallRuntime(ctx context.Context, tag string, use bool) (echors.Installed, error) {
	var rel echors.Release
	var err error
	if tag == "" {
		rel, err = a.Target(ctx)
	} else {
		rel, err = (&echors.Client{}).Find(ctx, tag)
	}
	if err != nil {
		return echors.Installed{}, err
	}
	inst, err := a.Store().Install(ctx, rel)
	if err != nil {
		return inst, err
	}
	if use {
		err = a.Store().Use(rel.Tag)
	}
	return inst, err
}

// EnsureRuntime installs the policy target if no runtime is current yet.
func (a *App) EnsureRuntime(ctx context.Context) (string, error) {
	if cur := a.Store().Current(); cur != "" {
		return cur, nil
	}
	inst, err := a.InstallRuntime(ctx, "", true)
	if err != nil {
		return "", fmt.Errorf("installing Echo-RS: %w", err)
	}
	return inst.Tag, nil
}

// Channels returns Echo-RS's channels (name → version), stable first in names.
func (a *App) Channels(ctx context.Context) (names []string, versions map[string]string, err error) {
	versions, err = (&echors.Client{}).Channels(ctx)
	return echors.ChannelNames(versions), versions, err
}

// SetRuntimePolicy saves the channel the servers follow, or the version they
// are pinned to.
func (a *App) SetRuntimePolicy(channel, pinned string) error {
	if channel != "pinned" && !echors.ChannelOK(channel) {
		return fmt.Errorf("unknown channel %q (use stable, beta or pinned)", channel)
	}
	old := a.Cfg.Runtime
	a.Cfg.Runtime.Channel, a.Cfg.Runtime.Pinned = channel, pinned
	if err := a.Save(); err != nil {
		a.Cfg.Runtime = old
		return err
	}
	return nil
}

// RuntimePolicyText describes what the servers follow, for listings
// ("channel stable, now 0.8.4").
func (a *App) RuntimePolicyText(versions map[string]string) string {
	r := a.Cfg.Runtime
	if r.Channel == "pinned" {
		return "pinned to " + r.Pinned
	}
	if v := versions[r.Channel]; v != "" {
		return "channel " + r.Channel + ", now " + v
	}
	return "channel " + r.Channel
}

// StayOn keeps the servers on the version tag, as picking a version does in
// the launcher: tag is installed if it isn't yet and made current, and the
// policy is pinned to it, so the next update check does not move the servers away again.
// Picking a channel (`runtime channel NAME`) ends it. The servers get the
// policy when they are next applied.
func (a *App) StayOn(ctx context.Context, tag string) error {
	st := a.Store()
	inst, err := st.Get(tag)
	if err != nil {
		if inst, err = a.InstallRuntime(ctx, tag, false); err != nil {
			return err
		}
	}
	if inst.Bad != "" {
		return fmt.Errorf("Echo-RS %s is marked bad: %s (`evr-docker runtime unmark %s` allows it again)", tag, inst.Bad, tag)
	}
	// The pin first: should the switch fail, the next update check still
	// moves the servers to the version picked, not away from it.
	if err := a.SetRuntimePolicy("pinned", tag); err != nil {
		return err
	}
	return st.Use(tag)
}

// ApplyRuntime gives the servers a changed runtime policy: idle ones are
// recreated now and one in a match once its match has ended, waiting up to
// MatchWait. Apply alone leaves a server in a match for a later apply.
func (a *App) ApplyRuntime(ctx context.Context, say func(string)) error {
	if len(a.Cfg.Instances) == 0 {
		return nil
	}
	before, err := a.containerIDs(ctx)
	if err != nil {
		return err
	}
	if _, err := a.Apply(ctx, false, say); err != nil {
		return err
	}
	if err := a.restartIdleOnOtherVersion(ctx, before, say); err != nil {
		return err
	}
	deadline := time.Now().Add(MatchWait)
	for {
		waiting, err := a.inMatchWithDrift(ctx)
		if err != nil || len(waiting) == 0 {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s still in a match after %s: `evr-docker server apply` once it ends gives it the change", strings.Join(waiting, ", "), MatchWait)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s not updated yet (%w): `evr-docker server apply` once its match ends gives it the change", strings.Join(waiting, ", "), ctx.Err())
		case <-time.After(matchPoll):
		}
		// only the servers whose match ended are recreated; the others'
		// "will update after its match" lines aren't repeated
		quiet := func(s string) {
			if !strings.Contains(s, "will update after its match") {
				say(s)
			}
		}
		if _, err := a.Apply(ctx, false, quiet); err != nil {
			return err
		}
	}
}

// restartIdleOnOtherVersion restarts each idle server that follows current
// but runs another version, so a
// version picked (or a channel's release installed) takes effect now. A
// server picks up current at each start of its process, which is otherwise only
// after its next match; one in a match still switches when the match ends.
//
// before has each server's container ID from before Apply: a container it
// created or recreated starts on current anyway, while its status
// file may still be the old one's.
func (a *App) restartIdleOnOtherVersion(ctx context.Context, before map[string]string, say func(string)) error {
	cur := a.Store().Current()
	if cur == "" {
		return nil
	}
	servers, err := a.Servers(ctx)
	if err != nil {
		return err
	}
	for _, s := range servers {
		in, ok := a.Cfg.Instance(s.Instance.Name)
		if !ok || in.Disabled || !s.Running() || before[in.Name] != s.Container.ID {
			continue // stopped, or (re)created just now
		}
		if s.State() == "starting" || s.Status.State == status.StateStarting || !s.Status.State.Idle() {
			continue // it starts on current anyway, or it is in a match
		}
		if rt := a.Cfg.Effective(*in).Runtime; rt != "" && rt != "current" {
			continue // pinned to its own version
		}
		if v := s.Status.RuntimeVersion; v == "" || echors.SameRelease(v, cur) {
			continue
		}
		if err := a.Restart(ctx, in.Name, true); err != nil {
			return fmt.Errorf("%s: %w", in.Name, err)
		}
		say(fmt.Sprintf("%s: idle on %s, restarting on %s", in.Name, s.Status.RuntimeVersion, cur))
	}
	return nil
}

// containerIDs maps each server to its container's ID ("" without one).
func (a *App) containerIDs(ctx context.Context) (map[string]string, error) {
	servers, err := a.Servers(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, s := range servers {
		if s.Container != nil {
			out[s.Instance.Name] = s.Container.ID
		}
	}
	return out, nil
}

// MatchWait is how long ApplyRuntime waits for matches to end; matchPoll how
// often it looks.
var (
	MatchWait = 45 * time.Minute
	matchPoll = 10 * time.Second
)

// inMatchWithDrift names the running servers whose container differs from
// the configuration and that host a match.
func (a *App) inMatchWithDrift(ctx context.Context) ([]string, error) {
	servers, err := a.Servers(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range servers {
		if s.Container != nil && s.Drift != "" && s.Running() && s.Status != nil && !s.Status.State.Idle() {
			out = append(out, s.Instance.Name)
		}
	}
	return out, nil
}

// StayOnPrevious is a rollback that stays: StayOn the previous version.
func (a *App) StayOnPrevious(ctx context.Context) (string, error) {
	prev := a.Store().Previous()
	if prev == "" {
		return "", errors.New("no previous runtime to roll back to")
	}
	return prev, a.StayOn(ctx, prev)
}

// Pickable returns the versions the servers can be kept on, newest first
// (echors.Pickable of a Runtimes list).
func Pickable(rts []RuntimeInfo) []string {
	var rels []echors.Release
	var installed []echors.Installed
	for _, r := range rts {
		if r.Remote != nil {
			rels = append(rels, *r.Remote)
		}
		if r.Installed {
			installed = append(installed, echors.Installed{Tag: r.Tag, Bad: r.Bad})
		}
	}
	return echors.Pickable(rels, installed)
}
