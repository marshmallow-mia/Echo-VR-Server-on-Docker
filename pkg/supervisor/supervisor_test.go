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
[ -f "$HOME_DIR/refuse" ] && { rm "$HOME_DIR/refuse"; echo "2026-12-24T13:00:00.1Z ERROR EchoVRCE refused the sign-in"; exit 0; }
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
		StopTimeout: 5 * time.Second, SignInPoll: 10 * time.Millisecond, ControlFile: filepath.Join(home, "control")}
	if err := auth.WriteAccount(home, auth.Account{RefreshToken: "r", Username: "host"}); err != nil {
		t.Fatal(err)
	}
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

// Without a sign-in the server shows a link, waits, and keeps what it gets; a
// refused one asks again.
func TestSignIn(t *testing.T) {
	mux := http.NewServeMux()
	var mu sync.Mutex
	asked, approved := 0, false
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
		json.NewEncoder(w).Encode(map[string]any{"status": "verified", "access_token": "e30.eyJ1aWQiOiJ1LTEiLCJ1c24iOiJob3N0In0.x", "refresh_token": "r-2", "refresh_token_expires_in": 100})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	var home string
	s, out := start(t, func(o *Options) {
		home = o.Home
		os.Remove(filepath.Join(home, auth.AccountFile))
		o.Auth = &auth.Client{HTTPURI: srv.URL, HTTPKey: "key"}
	})
	eventually(t, "the link", out, func() bool { return s.Status().SignInURL == "https://echovrce.com/device?code=AJ52" })
	mu.Lock()
	approved = true
	mu.Unlock()
	eventually(t, "registered", out, registered(s))
	if a, _ := auth.ReadAccount(home); a.RefreshToken != "r-2" || a.Username != "host" || a.API != srv.URL+"/v2" {
		t.Errorf("account %+v", a)
	}
	os.WriteFile(filepath.Join(home, "refuse"), nil, 0o644)
	s.Restart()
	eventually(t, "a second code", out, func() bool { mu.Lock(); defer mu.Unlock(); return asked == 2 })
	eventually(t, "registered again", out, registered(s))
}

func TestMissingVersion(t *testing.T) {
	s, out := start(t, func(o *Options) { o.Runtime = "v9.9.9" })
	eventually(t, "failed", out, func() bool {
		st := s.Status()
		return st.State == status.StateFailed && strings.Contains(st.LastError, "v9.9.9")
	})
	s.Restart()
}
