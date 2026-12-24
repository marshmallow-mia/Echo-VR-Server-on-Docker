package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/echors"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/status"
)

func releases(t *testing.T, tags ...string) *httptest.Server {
	return releasesWith(t, nil, tags...)
}

// releasesWith serves GitHub's releases of tags; the ones in pre are pre-releases.
func releasesWith(t *testing.T, pre map[string]bool, tags ...string) *httptest.Server {
	t.Helper()
	zips := map[string][]byte{}
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/echo-vrce/Echo-RS/releases", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, tag := range tags {
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			f, _ := zw.Create("x/" + echors.BinaryName + "")
			f.Write([]byte(tag))
			zw.Close()
			zips[tag] = buf.Bytes()
			sum := sha256.Sum256(buf.Bytes())
			out = append(out, map[string]any{"tag_name": tag, "prerelease": pre[tag], "published_at": "2026-10-21T00:00:00Z",
				"assets": []map[string]any{{"name": echors.AssetName("amd64"), "digest": "sha256:" + hex.EncodeToString(sum[:]), "browser_download_url": srv.URL + "/dl/" + tag}}})
		}
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, r *http.Request) { w.Write(zips[strings.TrimPrefix(r.URL.Path, "/dl/")]) })
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// fakeFleet simulates servers; a pinned server reports the pinned version
// and either registers or fails.
type fakeFleet struct {
	mu      sync.Mutex
	st      []status.Status
	works   bool
	pins    []string
	current func() string
}

func (f *fakeFleet) Statuses(context.Context) ([]status.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]status.Status(nil), f.st...), nil
}

func (f *fakeFleet) Pin(_ context.Context, instance, tag string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pins = append(f.pins, instance+"="+tag)
	for i := range f.st {
		if f.st[i].Instance != instance {
			continue
		}
		if tag == "" {
			f.st[i].RuntimeVersion, f.st[i].State = strings.TrimPrefix(f.current(), "v"), status.StateRegistered
		} else if f.works {
			f.st[i].RuntimeVersion, f.st[i].State = strings.TrimPrefix(tag, "v"), status.StateRegistered
		} else {
			f.st[i].RuntimeVersion, f.st[i].State, f.st[i].LastError = strings.TrimPrefix(tag, "v"), status.StateFailed, "boom"
		}
	}
	return nil
}

func setup(t *testing.T, works bool) (*Updater, *fakeFleet) {
	t.Helper()
	srv := releases(t, "v0.9.1", "v0.9.0")
	c := &echors.Client{BaseURL: srv.URL, Arch: "amd64"}
	store := echors.Store{Dir: filepath.Join(t.TempDir(), "echo-rs")}
	rel, err := c.Find(context.Background(), "v0.9.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Install(context.Background(), rel); err != nil {
		t.Fatal(err)
	}
	store.Use("v0.9.0")
	fleet := &fakeFleet{works: works, current: store.Current, st: []status.Status{
		{Instance: "echo-1", State: status.StateInSession, RuntimeVersion: "0.9.0"},
		{Instance: "echo-2", State: status.StateRegistered, RuntimeVersion: "0.9.0"},
	}}
	return &Updater{Store: store, Client: c, Fleet: fleet, CanaryTimeout: 2 * time.Second, Poll: 10 * time.Millisecond}, fleet
}

func TestRolloutSwitchesAfterCanary(t *testing.T) {
	u, fleet := setup(t, true)
	res, err := u.Run(context.Background(), Policy{Channel: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "switched" || res.Canary != "echo-2" || u.Store.Current() != "v0.9.1" || u.Store.Previous() != "v0.9.0" {
		t.Fatalf("%+v current=%s", res, u.Store.Current())
	}
	if strings.Join(fleet.pins, ",") != "echo-2=v0.9.1,echo-2=" {
		t.Errorf("pins %v (the server in a match must not be touched)", fleet.pins)
	}
	if res, _ := u.Run(context.Background(), Policy{Channel: "stable"}); res.Action != "up_to_date" {
		t.Errorf("second run: %+v", res)
	}
}

func TestRolloutRollsBackOnCanaryFailure(t *testing.T) {
	u, fleet := setup(t, false)
	res, err := u.Run(context.Background(), Policy{Channel: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "rolled_back" || u.Store.Current() != "v0.9.0" || !strings.Contains(res.Detail, "boom") {
		t.Fatalf("%+v current=%s", res, u.Store.Current())
	}
	if inst, _ := u.Store.Get("v0.9.1"); inst.Bad == "" {
		t.Error("failed version not marked bad")
	}
	if fleet.pins[len(fleet.pins)-1] != "echo-2=" {
		t.Errorf("canary not unpinned: %v", fleet.pins)
	}
	if _, _, available, _ := u.Check(context.Background(), Policy{Channel: "stable"}); available {
		t.Error("a version marked bad must not be offered again")
	}
}

func TestRolloutWaitsForIdleServer(t *testing.T) {
	u, fleet := setup(t, true)
	fleet.st[1].State = status.StateInSession
	u.CanaryTimeout = 100 * time.Millisecond
	res, err := u.Run(context.Background(), Policy{Channel: "stable"})
	if err != nil || res.Action != "installed_only" || u.Store.Current() != "v0.9.0" {
		t.Fatalf("%+v %v", res, err)
	}
}

// An agent stopped while the canary starts leaves the release unmarked and
// the canary back on current.
func TestCanaryStoppedIsNotAFailure(t *testing.T) {
	u, fleet := setup(t, false) // the canary never registers
	u.CanaryTimeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			fleet.mu.Lock()
			n := len(fleet.pins)
			fleet.mu.Unlock()
			if n > 0 {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	res, err := u.Run(ctx, Policy{Channel: "stable"})
	if err == nil || res.Action != "installed_only" || u.Store.Current() != "v0.9.0" {
		t.Fatalf("%+v err %v current=%s", res, err, u.Store.Current())
	}
	if inst, _ := u.Store.Get("v0.9.1"); inst.Bad != "" {
		t.Errorf("marked bad: %s", inst.Bad)
	}
	if strings.Join(fleet.pins, ",") != "echo-2=v0.9.1,echo-2=" {
		t.Errorf("pins %v: the canary must go back to current", fleet.pins)
	}
}

// followingFleet is a fakeFleet that knows which servers run current.
type followingFleet struct {
	*fakeFleet
	follows map[string]bool
}

func (f followingFleet) FollowsCurrent(context.Context) (map[string]bool, error) {
	return f.follows, nil
}

func TestCanarySkipsPinnedServers(t *testing.T) {
	u, fleet := setup(t, true)
	fleet.st = append([]status.Status{{Instance: "pinned", State: status.StateRegistered, RuntimeVersion: "0.8.9"}}, fleet.st...)
	u.Fleet = followingFleet{fleet, map[string]bool{"echo-1": true, "echo-2": true}}
	res, err := u.Run(context.Background(), Policy{Channel: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "switched" || res.Canary != "echo-2" {
		t.Fatalf("%+v", res)
	}
	if strings.Join(fleet.pins, ",") != "echo-2=v0.9.1,echo-2=" {
		t.Errorf("pins %v (the pinned server must keep its own release)", fleet.pins)
	}
}

func TestNoServerFollowsCurrent(t *testing.T) {
	u, fleet := setup(t, true)
	u.Fleet = followingFleet{fleet, map[string]bool{"echo-1": false, "echo-2": false}}
	res, err := u.Run(context.Background(), Policy{Channel: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "switched" || res.Canary != "" || u.Store.Current() != "v0.9.1" || len(fleet.pins) != 0 {
		t.Fatalf("%+v current=%s pins=%v", res, u.Store.Current(), fleet.pins)
	}
}

// stable is the newest full release, beta the newest of any kind; a host on
// a newer one than its channel names is moved back to that.
func TestTargetFollowsTheChannel(t *testing.T) {
	srv := releasesWith(t, map[string]bool{"v0.9.2-beta.1": true}, "v0.9.2-beta.1", "v0.9.1", "v0.9.0")
	u := &Updater{Client: &echors.Client{BaseURL: srv.URL, Arch: "amd64"}, Store: echors.Store{Dir: filepath.Join(t.TempDir(), "echo-rs")}}
	for ch, want := range map[string]string{"": "v0.9.1", "stable": "v0.9.1", "beta": "v0.9.2-beta.1"} {
		rel, err := u.Target(context.Background(), Policy{Channel: ch})
		if err != nil || rel.Tag != want {
			t.Errorf("channel %q: %s %v, want %s", ch, rel.Tag, err, want)
		}
	}
	if rel, err := u.Target(context.Background(), Policy{Channel: "pinned", Pinned: "v0.9.0"}); err != nil || rel.Tag != "v0.9.0" {
		t.Errorf("pinned: %s %v", rel.Tag, err)
	}
	rel, _ := u.Client.Find(context.Background(), "v0.9.2-beta.1")
	if _, err := u.Store.Install(context.Background(), rel); err != nil {
		t.Fatal(err)
	}
	u.Store.Use("v0.9.2-beta.1")
	if cur, target, available, err := u.Check(context.Background(), Policy{Channel: "stable"}); err != nil || !available || cur != "v0.9.2-beta.1" || target.Tag != "v0.9.1" {
		t.Errorf("back to stable: %s → %s available=%v %v", cur, target.Tag, available, err)
	}
}

// A version picked while the canary runs (the policy pinned to it) is kept:
// the canary's success no longer switches current to the release it tried.
func TestCanaryKeepsAPickMadeMeanwhile(t *testing.T) {
	u, fleet := setup(t, true)
	// the policy as read once the canary has registered: picked meanwhile
	u.Policy = func() Policy { return Policy{Channel: "pinned", Pinned: "v0.9.0"} }
	res, err := u.Run(context.Background(), Policy{Channel: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "installed_only" || u.Store.Current() != "v0.9.0" {
		t.Fatalf("%+v current=%s, want the pick v0.9.0 kept", res, u.Store.Current())
	}
	if got := fleet.pins[len(fleet.pins)-1]; got != "echo-2=" {
		t.Errorf("canary not unpinned: %v", fleet.pins)
	}
}
