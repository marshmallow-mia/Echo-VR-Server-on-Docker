package updates

import (
	"context"
	"errors"
	"fmt"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/echors"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/selfupdate"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/update"
)

// Self updates the tool binary. After runs once the new binary is in place
// (e.g. its post-update step).
type Self struct {
	U     *selfupdate.Updater
	After func(ctx context.Context, say func(string)) error
}

func (s *Self) Name() string  { return "self" }
func (s *Self) Title() string { return s.U.Binary }

func (s *Self) Check(ctx context.Context) (Status, error) {
	st := Status{Installed: s.U.Current}
	rels, err := s.U.Releases(ctx)
	if err != nil {
		return st, err
	}
	r, err := selfupdate.Pick(rels, s.U.Current, "")
	if err != nil {
		return st, err
	}
	st.Latest, st.Available = r.Tag, selfupdate.Newer(s.U.Current, r.Tag)
	return st, nil
}

func (s *Self) Versions(ctx context.Context) ([]string, error) {
	rels, err := s.U.Releases(ctx)
	var out []string
	for _, r := range rels {
		out = append(out, r.Tag)
	}
	return out, err
}

func (s *Self) Apply(ctx context.Context, version string, say func(string)) error {
	rels, err := s.U.Releases(ctx)
	if err != nil {
		return err
	}
	r, err := selfupdate.Pick(rels, s.U.Current, version)
	if err != nil {
		return err
	}
	if err := s.U.Apply(ctx, r, say); err != nil {
		return err
	}
	if s.After != nil {
		return s.After(ctx, say)
	}
	return nil
}

// Runtime rolls out Echo-RS releases with the canary updater.
type Runtime struct {
	U      *update.Updater
	Policy func() update.Policy
}

func (r *Runtime) Name() string  { return "runtime" }
func (r *Runtime) Title() string { return "Echo-RS" }

func (r *Runtime) Check(ctx context.Context) (Status, error) {
	cur, target, available, err := r.U.Check(ctx, r.Policy())
	return Status{Installed: orNone(cur), Latest: target.Tag, Available: available}, err
}

func (r *Runtime) Versions(ctx context.Context) ([]string, error) {
	c := r.U.Client
	if c == nil {
		c = &echors.Client{}
	}
	rels, err := c.List(ctx)
	var out []string
	for _, rel := range rels {
		if rel.Blocked == "" {
			out = append(out, rel.Tag)
		}
	}
	return out, err
}

func (r *Runtime) Apply(ctx context.Context, version string, say func(string)) error {
	p := r.Policy()
	if version != "" {
		p = update.Policy{Channel: "pinned", Pinned: version}
	}
	u := *r.U
	u.Log = say
	res, err := u.Run(ctx, p)
	if err != nil {
		return err
	}
	switch res.Action {
	case "up_to_date":
		say("already on " + res.From)
	case "switched":
		say(fmt.Sprintf("now on %s; servers switch once nobody plays on them", res.To))
	case "rolled_back":
		return fmt.Errorf("%s failed on canary %s: %s; staying on %s", res.To, res.Canary, res.Detail, res.From)
	default:
		return errors.New(res.To + " installed but not rolled out yet: " + res.Detail)
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
