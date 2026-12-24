package echors

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Channels: stable is Echo-RS's newest full release, beta its newest release
// of any kind.
const (
	Stable         = "stable"
	Beta           = "beta"
	DefaultChannel = Stable
)

// ChannelOK reports whether name is a channel.
func ChannelOK(name string) bool { return name == Stable || name == Beta }

// ChannelName is a configured channel: empty is stable, and so is any channel
// nEVR had that Echo-RS doesn't.
func ChannelName(name string) string {
	if name == "pinned" || ChannelOK(name) {
		return name
	}
	return DefaultChannel
}

// Channels returns what each channel names now: name → version (without "v").
func (c *Client) Channels(ctx context.Context) (map[string]string, error) {
	rels, err := c.List(ctx)
	if err != nil {
		return nil, err
	}
	return ChannelsOf(rels), nil
}

// ChannelsOf reads the channels from a list of releases, newest first.
func ChannelsOf(rels []Release) map[string]string {
	out := map[string]string{}
	for _, r := range rels {
		if r.Blocked != "" {
			continue
		}
		v := strings.TrimPrefix(r.Tag, "v")
		if out[Beta] == "" {
			out[Beta] = v
		}
		if out[Stable] == "" && !r.Prerelease {
			out[Stable] = v
		}
	}
	return out
}

// ChannelNames returns the channels in chs, stable first.
func ChannelNames(chs map[string]string) []string {
	var out []string
	for _, n := range []string{Stable, Beta} {
		if chs[n] != "" {
			out = append(out, n)
		}
	}
	return out
}

// Channel returns the release a channel names now.
func (c *Client) Channel(ctx context.Context, name string) (Release, error) {
	rels, err := c.List(ctx)
	if err != nil {
		return Release{}, err
	}
	name = ChannelName(name)
	tag := "v" + ChannelsOf(rels)[name]
	if i := slices.IndexFunc(rels, func(r Release) bool { return r.Tag == tag }); i >= 0 {
		return rels[i], nil
	}
	return Release{}, fmt.Errorf("Echo-RS has no release on the %s channel", name)
}

// Pickable returns the versions a host can be kept on, newest first: the
// releases it can install and the installed ones, without those whose rollout
// failed.
func Pickable(rels []Release, installed []Installed) []string {
	skip, seen := map[string]bool{}, map[string]bool{}
	for _, in := range installed {
		skip[in.Tag] = in.Bad != ""
	}
	var out []string
	add := func(tag string) {
		if !seen[tag] && !skip[tag] {
			seen[tag] = true
			out = append(out, tag)
		}
	}
	for _, r := range rels {
		if r.Blocked == "" {
			add(r.Tag)
		}
	}
	for _, in := range installed {
		add(in.Tag)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, aerr := ParseVersion(out[i])
		b, berr := ParseVersion(out[j])
		return aerr == nil && (berr != nil || b.Less(a))
	})
	return out
}

// PickLabel is a version picker's label for tag: the channels that name it now
// and whether it is current ("v0.8.4 (stable, current)").
func PickLabel(tag string, channels map[string]string, current string) string {
	var notes []string
	for _, n := range ChannelNames(channels) {
		if SameRelease(channels[n], tag) {
			notes = append(notes, n)
		}
	}
	if tag == current {
		notes = append(notes, "current")
	}
	if len(notes) == 0 {
		return tag
	}
	return tag + " (" + strings.Join(notes, ", ") + ")"
}
