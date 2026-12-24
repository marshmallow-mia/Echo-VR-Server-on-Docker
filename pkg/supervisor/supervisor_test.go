package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/echors"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/match"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/status"
)

// fakeServer acts like Echo-RS: it registers, writes its status file, ends at
// once on SIGINT and, once empty, on "drain".
const fakeServer = `#!/bin/bash
while [ $# -gt 0 ]; do
  case $1 in --status-file) st=$2;; --udp-port) port=$2;; esac
  shift
done
trap 'exit 0' INT
echo "$* $ERS_UPSTREAM" > "$HOME_DIR/started"
[ -f "$HOME_DIR/signed-out" ] && { rm "$HOME_DIR/signed-out"; echo "2026-12-24T13:00:00.1Z ERROR EchoVRCE refused the sign-in (401: invalid or expired refresh token): sign in with Discord again"; exit 0; }
[ -f "$HOME_DIR/refuse" ] && { rm "$HOME_DIR/refuse"; echo "2026-12-24T13:00:00.1Z ERROR the backend refused the first game server: none will try again (fix the setup, then restart the server) instance=0 reason=\"no guild\""; while :; do sleep 0.05; done; }
echo "2026-12-24T13:00:00.1Z DEBUG registered instance=0 server_id=77 external_ip=192.0.2.7"
echo "2026-12-24T13:00:00.1Z  INFO hello"
[ -f "$HOME_DIR/status-src" ] && cp "$HOME_DIR/status-src" "$st"
while :; do
  if read -t 0.05 l; then [ "$l" = drain ] && exit 0; fi
done
`

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func install(t *testing.T, store, tag string) {
	t.Helper()
	dir := filepath.Join(store, tag)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, echors.BinaryName), []byte(fakeServer), 0o755); err != nil {
		t.Fatal(err)
	}
}

func use(t *testing.T, store, tag string) {
	t.Helper()
	link := filepath.Join(store, echors.CurrentLink)
	os.Remove(link)
	if err := os.Symlink(tag, link); err != nil {
		t.Fatal(err)
	}
}

func start(t *testing.T, change func(*Options)) (*Supervisor, *lockedBuffer) {
	t.Helper()
	home, store, out := t.TempDir(), t.TempDir(), &lockedBuffer{}
	install(t, store, "v0.8.4")
	use(t, store, "v0.8.4")
	t.Setenv("HOME_DIR", home)
	o := Options{Instance: "echo-1", StoreDir: store, Home: home, Port: 6792, Console: out, Poll: 20 * time.Millisecond,
		StopTimeout: 5 * time.Second, ControlFile: filepath.Join(home, "control")}
	o.Account = auth.Account{DiscordID: "100000000000000001", Password: "right&1"}
	srv := backend(t)
	o.Auth = &auth.Client{HTTPURI: srv.URL}
	if change != nil {
		change(&o)
	}
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = s.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(8 * time.Second):
			t.Error("the supervisor did not stop")
		}
		if st := s.Status().State; st != status.StateStopped {
			t.Errorf("state after the stop: %s", st)
		}
	})
	return s, out
}

func eventually(t *testing.T, what string, out *lockedBuffer, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("never happened: %s\n%s", what, out)
}

func registered(s *Supervisor) func() bool {
	return func() bool { return s.Status().State == status.StateRegistered }
}

func TestRegistersAndSwitchesVersion(t *testing.T) {
	var store string
	s, out := start(t, func(o *Options) { store = o.StoreDir })
	eventually(t, "registered", out, registered(s))
	if st := s.Status(); st.PublicIP != "192.0.2.7" || st.RuntimeVersion != "v0.8.4" || st.Account != "host" {
		t.Errorf("%+v", st)
	}
	// The console follows the status, a moment later.
	eventually(t, "the console's lines", out, func() bool {
		o := out.String()
		return strings.Contains(o, ReadyMarker) && strings.Contains(o, "hello")
	})
	if o := out.String(); strings.Contains(o, "DEBUG") {
		t.Errorf("console:\n%s", o)
	}
	install(t, store, "v0.8.5")
	use(t, store, "v0.8.5")
	eventually(t, "the switch to v0.8.5", out, func() bool {
		st := s.Status()
		return st.RuntimeVersion == "v0.8.5" && st.State == status.StateRegistered
	})
}

func TestControlFileRestarts(t *testing.T) {
	var ctl string
	s, out := start(t, func(o *Options) { ctl = o.ControlFile })
	eventually(t, "registered", out, registered(s))
	time.Sleep(50 * time.Millisecond) // a file from before the start is stale
	os.WriteFile(ctl, []byte("restart\n"), 0o644)
	eventually(t, "the restart", out, func() bool { st := s.Status(); return st.Restarts == 1 && st.State == status.StateRegistered })
}

func TestFollowsTheMatch(t *testing.T) {
	var home string
	src := `{"servers":[{"port":6792,"session":{"lobby":"L1","mode":"Arena (public)","map":"Arena","players":[],"score":{"blue":4,"orange":2,"clock_s":100,"phase":"Playing"}}}]}`
	s, out := start(t, func(o *Options) {
		home = o.Home
		os.WriteFile(filepath.Join(home, "status-src"), []byte(src), 0o644)
	})
	eventually(t, "in a match", out, func() bool { return s.Status().State == status.StateInSession })
	eventually(t, "the match in match.json", out, func() bool {
		m, err := match.ReadMatch(home)
		return err == nil && m.Active && m.Blue != nil && m.Blue.Points == 4
	})
	os.WriteFile(filepath.Join(home, "echo-rs-status.json"), []byte(`{"servers":[{"port":6792}]}`), 0o644)
	eventually(t, "the match over", out, func() bool {
		m, err := match.ReadMatch(home)
		return s.Status().State == status.StateRegistered && err == nil && !m.Active
	})
}

// backend takes the password "right&1" only.
func backend(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["password"] != "right&1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"token":"e30.eyJ1c24iOiJob3N0In0.x"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The server registers with the account, which is in its environment only.
func TestSignIn(t *testing.T) {
	var home string
	s, out := start(t, func(o *Options) { home = o.Home })
	eventually(t, "registered", out, registered(s))
	if s.Status().Account != "host" {
		t.Errorf("account %q", s.Status().Account)
	}
	b, _ := os.ReadFile(filepath.Join(home, "started"))
	if !strings.Contains(string(b), "/serverdb?discordid=100000000000000001&password=right%261") {
		t.Errorf("started with %s", b)
	}
	if args := strings.Join(s.args(), " "); strings.Contains(args, "password") || strings.Contains(out.String(), "right") {
		t.Errorf("the password shows: %s\n%s", args, out)
	}
}

// Without a password the server shows a link, starts once it is approved, keeps
// the sign-in, and asks again when EchoVRCE drops it or the host signs it out.
func TestSignInByCode(t *testing.T) {
	var mu sync.Mutex
	asked, approved := 0, false
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/rpc/device/auth/request", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		asked++
		w.Write([]byte(`{"code":"AJ52","expires_in":300}`))
	})
	mux.HandleFunc("/v2/rpc/device/auth/poll", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !approved {
			w.Write([]byte(`{"status":"pending"}`))
			return
		}
		w.Write([]byte(`{"status":"verified","access_token":"e30.eyJ1c24iOiJob3N0In0.x","refresh_token":"r"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	approve := func(v bool) { mu.Lock(); approved = v; mu.Unlock() }
	var home string
	s, out := start(t, func(o *Options) {
		home, o.SignInPoll = o.Home, 10*time.Millisecond
		o.Account, o.Auth = auth.Account{}, &auth.Client{HTTPURI: srv.URL}
	})
	waits := func() bool {
		st := s.Status()
		return st.State == status.StateAwaitingApproval && st.SignInURL == "https://echovrce.com/login/device?code=AJ52" && st.PID == 0
	}
	eventually(t, "the link", out, waits)
	approve(true)
	eventually(t, "registered", out, registered(s))
	args, _ := os.ReadFile(filepath.Join(home, "started"))
	if !strings.Contains(string(args), "account.json") && s.Status().Account != "host" || s.Status().SignInURL != "" {
		t.Errorf("args %s, status %+v", args, s.Status())
	}
	// A restart keeps the sign-in.
	s.Restart()
	eventually(t, "a restart", out, func() bool { return s.Status().Restarts == 1 && registered(s)() })
	if asked != 1 {
		t.Errorf("asked for %d codes", asked)
	}
	// EchoVRCE dropped it.
	approve(false)
	os.WriteFile(filepath.Join(home, "signed-out"), nil, 0o644)
	s.Restart()
	eventually(t, "a new link", out, waits)
	approve(true)
	eventually(t, "registered again", out, registered(s))
	approve(false)
	os.WriteFile(filepath.Join(home, "control"), []byte("sign-out\n"), 0o644)
	eventually(t, "a link after signing out", out, waits)
	if strings.Contains(out.String(), "refresh_token") {
		t.Errorf("console: %s", out)
	}
}

// A missing or refused account is said on the console, and nothing starts.
func TestBadAccount(t *testing.T) {
	for want, acc := range map[string]auth.Account{
		"Set EVR_DISCORD_ID and EVR_PASSWORD": {Password: "right&1"},
		"did not accept the Discord ID":       {DiscordID: "100000000000000001", Password: "wrong"},
		"17 to 20 digits":                     {DiscordID: "me", Password: "right&1"},
	} {
		s, out := start(t, func(o *Options) { o.Account = acc })
		eventually(t, want, out, func() bool {
			st := s.Status()
			return strings.Contains(out.String(), want) && st.State == status.StateFailed && st.Reason == ReasonSignIn && st.PID == 0
		})
	}
}

// EchoVRCE not answering says nothing about the account: the server starts.
func TestBackendDown(t *testing.T) {
	s, out := start(t, func(o *Options) { o.Auth = &auth.Client{HTTPURI: "http://127.0.0.1:1"} })
	eventually(t, "registered", out, registered(s))
	if !strings.Contains(out.String(), "starting anyway") {
		t.Errorf("console: %s", out)
	}
}

// Echo-RS gives up on a refused registration: the supervisor says why.
func TestRefused(t *testing.T) {
	s, out := start(t, func(o *Options) { os.WriteFile(filepath.Join(o.Home, "refuse"), nil, 0o644) })
	eventually(t, "the refusal", out, func() bool {
		return strings.Contains(out.String(), "EchoVRCE refused the server: no guild") && s.Status().Reason == ReasonRegistration
	})
	s.Restart()
	eventually(t, "registered", out, registered(s))
}

func TestMissingVersion(t *testing.T) {
	s, out := start(t, func(o *Options) { o.Runtime = "v9.9.9" })
	eventually(t, "failed", out, func() bool {
		st := s.Status()
		return st.State == status.StateFailed && strings.Contains(st.LastError, "v9.9.9")
	})
	s.Restart()
}
