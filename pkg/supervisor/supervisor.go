// Package supervisor runs one Echo VR game server (Echo-RS): it signs it in to
// EchoVRCE, starts it, follows its log and status file, restarts it when it
// ends and moves it to another version once it hosts nobody.
package supervisor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/echors"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/match"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/status"
)

// ReadyMarker starts the line printed once the server is registered; the
// Pterodactyl egg uses it as its "done" string.
const ReadyMarker = "[evr] READY"

// Backends.
const (
	BackendEchoVRCE = "echovrce" // EchoVRCE's matchmaker
	BackendBuiltin  = "builtin"  // Echo-RS's own login and matchmaking, for a LAN or a test
)

// Reasons a server doesn't run (status.Status.Reason).
const (
	ReasonConfig       = "invalid_config"
	ReasonRegistration = "registration_failed"
	ReasonSignIn       = "sign_in"
)

// Options configure a supervisor. Zero durations take the defaults.
type Options struct {
	Instance string
	// StoreDir holds one directory per Echo-RS version plus a "current"
	// symlink (echors.Store); Runtime is a tag or "current". BundledDir is the
	// image's own copy, laid out the same, used when the store has none.
	StoreDir, BundledDir, Runtime string
	// Home is the instance's writable directory.
	Home string
	Port int

	Backend      string // default BackendEchoVRCE
	Upstream     string // another matchmaker URL than EchoVRCE's
	Regions      []string
	Guilds       []string
	TickRate     int  // frames a second; default 120
	AllocateOnly bool // stay out of public matchmaking
	ExtraArgs    []string

	// Account is the EchoVRCE account the server registers with by password.
	// Without a password the server asks for a code to approve and keeps its
	// own sign-in in Home.
	Account auth.Account
	Auth    *auth.Client // default the public backend

	RegisterTimeout time.Duration // start → registered; default 180s
	StopTimeout     time.Duration // Ctrl+C → hard kill; default 25s
	Heartbeat       time.Duration // status rewrite interval; default 15s
	Poll            time.Duration // how often the status file and the store are read; default 2s
	SignInPoll      time.Duration // how often an unapproved code is asked about; default 3s

	// Console receives the supervisor's own lines and the server lines Filter keeps.
	Console io.Writer
	Filter  func(line string) bool // nil uses DefaultFilter
	// Commands, when set, is read for console commands.
	Commands io.Reader
	// ControlFile, when set, is polled for one-shot commands written by host
	// tools ("restart"); it is removed after reading.
	ControlFile string
}

func (o *Options) defaults() {
	set := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	set(&o.RegisterTimeout, 180*time.Second)
	set(&o.StopTimeout, 25*time.Second)
	set(&o.Heartbeat, 15*time.Second)
	set(&o.Poll, 2*time.Second)
	set(&o.SignInPoll, 3*time.Second)
	if o.Runtime == "" {
		o.Runtime = echors.CurrentLink
	}
	if o.Backend == "" {
		o.Backend = BackendEchoVRCE
	}
	if o.TickRate == 0 {
		o.TickRate = 120
	}
	if o.Auth == nil {
		o.Auth = &auth.Client{}
	}
	if o.Console == nil {
		o.Console = os.Stdout
	}
	if o.Filter == nil {
		o.Filter = DefaultFilter
	}
}

// Supervisor runs the restart loop for one instance.
type Supervisor struct {
	o Options

	mu      sync.Mutex
	st      status.Status
	proc    *os.Process
	stdin   io.Writer
	checked bool // EchoVRCE took the account
	drained bool // the running server was told to end once it is empty
	restart chan struct{}
	out     sync.Mutex
}

// New validates opts and returns a supervisor.
func New(o Options) (*Supervisor, error) {
	o.defaults()
	if o.Instance == "" || o.Home == "" || (o.StoreDir == "" && o.BundledDir == "") {
		return nil, errors.New("supervisor: instance, home and a directory with Echo-RS are required")
	}
	if o.Port == 0 {
		return nil, errors.New("supervisor: a game port is required")
	}
	if o.Backend != BackendEchoVRCE && o.Backend != BackendBuiltin {
		return nil, fmt.Errorf("supervisor: unknown backend %q", o.Backend)
	}
	return &Supervisor{
		o:       o,
		st:      status.Status{Instance: o.Instance, Port: o.Port, State: status.StateStopped},
		restart: make(chan struct{}, 1),
	}, nil
}

func (s *Supervisor) serverStatusPath() string { return filepath.Join(s.o.Home, "echo-rs-status.json") }

// Status returns a copy of the current status.
func (s *Supervisor) Status() status.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

func (s *Supervisor) update(f func(*status.Status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.st.State
	f(&s.st)
	if s.st.State != prev {
		s.st.Since = time.Now().UTC()
	}
	if err := status.Write(filepath.Join(s.o.Home, status.FileName), s.st); err != nil {
		s.logf("cannot write status: %v", err)
	}
}

func (s *Supervisor) logf(format string, args ...any) { s.print(fmt.Sprintf("[evr] "+format, args...)) }

func (s *Supervisor) print(line string) {
	s.out.Lock()
	defer s.out.Unlock()
	fmt.Fprintln(s.o.Console, line)
}

// Run blocks until ctx is cancelled, restarting the server as needed.
func (s *Supervisor) Run(ctx context.Context) error {
	if s.o.Commands != nil {
		go s.readCommands(ctx)
	}
	if s.o.ControlFile != "" {
		go s.watchControl(ctx)
	}
	go s.heartbeat(ctx)
	// A match.json left active by a container that went away is over.
	if m, err := match.ReadMatch(s.o.Home); err == nil && m.Active {
		m.Active, m.EndedAt = false, m.UpdatedAt
		_ = match.WriteMatch(s.o.Home, m)
	}
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		if err := s.signIn(ctx); err != nil {
			if ctx.Err() != nil {
				break
			}
			s.logf("%v; trying again in %s", err, backoff)
			state := status.StateFailed
			if s.byCode() {
				state = status.StateBackoff // nothing the host has to set
			}
			s.fail(state, ReasonSignIn, err.Error(), backoff)
			s.wait(ctx, backoff)
			backoff = min(backoff*2, 5*time.Minute)
			continue
		}
		started := time.Now()
		res := s.runOnce(ctx)
		if ctx.Err() != nil {
			break
		}
		s.update(func(st *status.Status) {
			st.LastExitCode, st.PID = &res.code, 0
			st.Session, st.GameType, st.Map, st.Players = "", "", "", 0
			st.ServerDB, st.ServerDBSince, st.ServerDBReconnects = "", time.Time{}, 0
			e := status.Exit{At: time.Now().UTC(), Code: res.code, Clean: res.clean, Uptime: int(time.Since(started).Seconds())}
			if !res.clean {
				e.Reason = res.detail
			}
			st.AddExit(e)
		})
		if res.registered {
			backoff = 5 * time.Second
		}
		switch {
		case res.clean:
			s.logf("the server ended (code %d); starting it again", res.code)
		case res.reason == ReasonSignIn:
			s.logf("EchoVRCE no longer takes this server's sign-in; it needs a new code")
		default:
			w := backoff
			backoff = min(backoff*2, 5*time.Minute)
			s.logf("the server stopped (code %d): %s; starting it again in %s", res.code, res.detail, w)
			state := status.StateBackoff
			if res.reason == ReasonConfig {
				state = status.StateFailed
			}
			s.fail(state, res.reason, res.detail, w)
			s.wait(ctx, w)
		}
		s.update(func(st *status.Status) { st.Restarts++ })
	}
	s.update(func(st *status.Status) {
		st.State, st.PID, st.NextStart, st.SignInURL, st.SignInExpires = status.StateStopped, 0, time.Time{}, "", time.Time{}
	})
	s.logf("stopped")
	return nil
}

func (s *Supervisor) fail(state status.State, reason, detail string, wait time.Duration) {
	s.update(func(st *status.Status) {
		st.State, st.Reason, st.LastError, st.NextStart = state, reason, detail, time.Now().Add(wait).UTC()
		st.SignInURL, st.SignInExpires = "", time.Time{}
	})
}

func (s *Supervisor) wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	case <-s.restart:
	}
}

// byCode reports whether the server has a sign-in of its own instead of the
// host's password.
func (s *Supervisor) byCode() bool {
	return s.o.Backend == BackendEchoVRCE && s.o.Account.Password == ""
}

// signIn checks the account before Echo-RS starts with it, which doesn't say
// when EchoVRCE refuses one. When EchoVRCE can't be asked the server starts all
// the same: Echo-RS keeps trying.
func (s *Supervisor) signIn(ctx context.Context) error {
	if s.byCode() {
		return s.link(ctx)
	}
	if s.o.Backend != BackendEchoVRCE || s.checked {
		return nil
	}
	if err := s.o.Account.Validate(); err != nil {
		if errors.Is(err, auth.ErrNoAccount) {
			return fmt.Errorf("%w. Set EVR_DISCORD_ID and EVR_PASSWORD, or neither to sign in with a code", err)
		}
		return err
	}
	in, err := s.o.Auth.Login(ctx, s.o.Account)
	if errors.Is(err, auth.ErrBadCredentials) {
		return err
	}
	if err != nil {
		if ctx.Err() == nil {
			s.logf("%v; starting anyway", err)
		}
		return nil
	}
	s.checked = true
	s.logf("signed in as %s", in.Username)
	s.update(func(st *status.Status) { st.Account = in.Username })
	return nil
}

// link makes sure the server has a sign-in of its own: the one it has, one nEVR
// left behind, or a new one from a code the host approves. It waits for the
// approval as long as it takes, with a new code whenever one runs out.
func (s *Supervisor) link(ctx context.Context) error {
	if l, err := auth.ReadLinked(s.o.Home); err == nil && l.RefreshToken != "" {
		s.update(func(st *status.Status) { st.Account = l.Username })
		return nil
	} else if errors.Is(err, os.ErrNotExist) {
		if l, ok := auth.FromNevr(s.o.Home); ok {
			s.logf("trying the sign-in this server had with nEVR")
			return s.keep(l)
		}
	}
	for {
		code, err := s.o.Auth.RequestCode(ctx)
		if err != nil {
			return fmt.Errorf("asking EchoVRCE for a sign-in code: %w", err)
		}
		expires := code.Expires.UTC()
		s.update(func(st *status.Status) {
			st.State, st.SignInURL, st.SignInExpires, st.Reason, st.LastError, st.NextStart = status.StateAwaitingApproval, code.URL(), expires, "", "", time.Time{}
		})
		s.logf("approve this server: open %s and sign in with the host account by %s UTC (a new code follows if this one runs out)", code.URL(), expires.Format("15:04"))
		l, err := s.o.Auth.WaitApproved(ctx, code, s.o.SignInPoll)
		if errors.Is(err, auth.ErrCodeExpired) {
			continue
		}
		if err != nil {
			return fmt.Errorf("waiting for the sign-in code's approval: %w", err)
		}
		s.logf("signed in as %s", l.Username)
		return s.keep(l)
	}
}

func (s *Supervisor) keep(l auth.Linked) error {
	if base, custom := s.o.Auth.Custom(); custom {
		l.API, l.HTTPKey = base+"/v2", "none" // Echo-RS takes the address only with a key
	}
	if err := auth.WriteLinked(s.o.Home, l); err != nil {
		return fmt.Errorf("keeping the sign-in: %w", err)
	}
	s.update(func(st *status.Status) {
		st.State, st.Account, st.SignInURL, st.SignInExpires = status.StateStarting, l.Username, "", time.Time{}
	})
	return nil
}

// resolve returns the server to run; "current" is read again every time, so a
// switched version is noticed.
func (s *Supervisor) resolve() (bin, version string, err error) {
	for _, dir := range []string{s.o.StoreDir, s.o.BundledDir} {
		if dir == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(filepath.Join(dir, s.o.Runtime))
		if err != nil {
			continue
		}
		bin := filepath.Join(real, echors.BinaryName)
		if _, err := os.Stat(bin); err == nil {
			return bin, filepath.Base(real), nil
		}
	}
	return "", "", fmt.Errorf("Echo-RS %s is not installed", s.o.Runtime)
}

func (s *Supervisor) args() []string {
	home := func(p string) string { return filepath.Join(s.o.Home, p) }
	a := []string{
		"--bind", "127.0.0.1:7777", "--data-dir", home("server-data"), "--status-file", s.serverStatusPath(),
		"--udp-port", strconv.Itoa(s.o.Port), "--frame-hz", strconv.Itoa(s.o.TickRate), "--no-upnp",
		"--log", "info,echo_rust_server::engine=debug",
	}
	if s.o.Backend == BackendBuiltin {
		// Its own matchmaking needs a lobby beside the match: the next port too.
		a = append(a, "--backend", "builtin", "--min-idle", "2", "--max-instances", "2")
	} else {
		// One game server on the one port this instance has. "echorelay" is the
		// mode for EchoVRCE's server route: "nakama" never sends the sign-in.
		a = append(a, "--backend", "echorelay", "--min-idle", "1", "--max-instances", "1")
		if s.byCode() {
			a = append(a, "--account-file", home(auth.LinkedFile))
		}
		if len(s.o.Regions) > 0 {
			a = append(a, "--region", strings.Join(s.o.Regions, ","))
		}
		if len(s.o.Guilds) > 0 {
			a = append(a, "--guilds", strings.Join(s.o.Guilds, ","))
		}
		if s.o.AllocateOnly {
			a = append(a, "--allocate-only")
		}
	}
	return append(a, s.o.ExtraArgs...)
}

type result struct {
	code       int
	clean      bool // ended because it was asked to
	registered bool
	reason     string
	detail     string
}

func (s *Supervisor) runOnce(ctx context.Context) result {
	bin, version, err := s.resolve()
	if err != nil {
		return result{code: -1, reason: ReasonConfig, detail: err.Error()}
	}
	_ = os.Remove(s.serverStatusPath()) // the last run's
	cmd := exec.Command(bin, s.args()...)
	cmd.Dir = s.o.Home
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	if s.byCode() {
		if s.o.Upstream != "" {
			cmd.Env = append(cmd.Env, "ERS_UPSTREAM="+s.o.Upstream)
		}
	} else if s.o.Backend == BackendEchoVRCE {
		// Not an argument: it holds the password.
		cmd.Env = append(cmd.Env, "ERS_UPSTREAM="+s.o.Account.Upstream(s.o.Upstream))
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return result{code: -1, detail: err.Error()}
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return result{code: -1, detail: err.Error()}
	}
	defer pr.Close()
	cmd.Stdout, cmd.Stderr = pw, pw
	err = cmd.Start()
	pw.Close()
	if err != nil {
		return result{code: -1, reason: ReasonConfig, detail: "starting Echo-RS: " + err.Error()}
	}
	s.mu.Lock()
	s.proc, s.stdin, s.drained = cmd.Process, stdin, false
	s.mu.Unlock()
	s.logf("starting %s on port %d (Echo-RS %s)", s.o.Instance, s.o.Port, version)
	s.update(func(st *status.Status) {
		st.State, st.PID, st.RuntimeVersion, st.Reason, st.LastError, st.NextStart = status.StateStarting, cmd.Process.Pid, version, "", "", time.Time{}
	})

	lines := make(chan string, 256)
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	exited := make(chan int, 1)
	go func() {
		_ = cmd.Wait()
		exited <- cmd.ProcessState.ExitCode()
	}()

	var res result
	var last string // the last warning or error, to say why it ended
	line := func(raw string) {
		ev := parse(raw)
		if s.o.Filter(raw) {
			s.print(Clean(raw))
		}
		if ev.level == "ERROR" || ev.level == "WARN" || strings.HasPrefix(ev.text, "Error:") {
			last = ev.text
		}
		s.handle(ev, &res)
	}
	register := time.NewTimer(s.o.RegisterTimeout)
	defer register.Stop()
	kill := time.NewTimer(time.Hour)
	kill.Stop()
	defer kill.Stop()
	poll := time.NewTicker(s.o.Poll)
	defer poll.Stop()
	var tr match.Tracker
	defer func() { s.finish(&tr) }()
	done, stopping := ctx.Done(), false
	for {
		select {
		case raw, ok := <-lines:
			if !ok {
				lines = nil
				continue
			}
			line(raw)
			if res.reason == ReasonRegistration && done != nil && !stopping {
				stopping = true // it would not try again by itself
				_ = cmd.Process.Signal(syscall.SIGINT)
				kill.Reset(s.o.StopTimeout)
			}
		case <-poll.C:
			s.follow(&tr)
			s.switchVersion(version)
		case <-register.C:
			if !res.registered && done != nil && !stopping {
				stopping = true
				res.reason, res.detail = ReasonRegistration, fmt.Sprintf("EchoVRCE did not take the registration within %s; is UDP port %d open to the internet?", s.o.RegisterTimeout, s.o.Port)
				_ = cmd.Process.Signal(syscall.SIGINT)
				kill.Reset(s.o.StopTimeout)
			}
		case <-done:
			done = nil
			s.update(func(st *status.Status) { st.State = status.StateStopping })
			s.logf("stopping the server")
			_ = cmd.Process.Signal(syscall.SIGINT)
			kill.Reset(s.o.StopTimeout)
		case <-kill.C:
			s.logf("the server did not stop within %s; killing it", s.o.StopTimeout)
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		case res.code = <-exited:
			for drain := time.After(time.Second); lines != nil; {
				select {
				case raw, ok := <-lines:
					if !ok {
						lines = nil
						continue
					}
					line(raw)
				case <-drain:
					lines = nil
				}
			}
			s.mu.Lock()
			s.proc, s.stdin = nil, nil
			s.mu.Unlock()
			if res.reason == ReasonSignIn {
				if err := auth.Unlink(s.o.Home); err != nil {
					s.logf("cannot drop the old sign-in: %v", err)
				}
				return res
			}
			res.clean = res.reason == "" && res.code == 0
			if !res.clean && res.detail == "" {
				if res.detail = last; last == "" {
					res.detail = "it ended unexpectedly"
				}
			}
			return res
		}
	}
}

func (s *Supervisor) handle(ev event, res *result) {
	switch ev.kind {
	case kindRegistered:
		if ev.port != s.o.Port && ev.port != 0 {
			return // the built-in backend's second game server
		}
		again := res.registered
		res.registered = true
		s.update(func(st *status.Status) {
			if st.State == status.StateStarting {
				st.State = status.StateRegistered
			}
			if ev.ip != "" {
				st.PublicIP = ev.ip
			}
			st.ServerID, st.Reason, st.LastError = ev.id, "", ""
			st.Registrations++
			if again {
				st.ServerDBReconnects++
			}
			if st.ServerDB != "connected" {
				st.ServerDB, st.ServerDBSince = "connected", time.Now().UTC()
			}
		})
		if !again {
			s.logf("%s registered as %s:%d", strings.TrimPrefix(ReadyMarker, "[evr] "), ev.ip, s.o.Port)
		}
	case kindUnreachable:
		s.update(func(st *status.Status) {
			if st.ServerDB != "disconnected" {
				st.ServerDB, st.ServerDBSince = "disconnected", time.Now().UTC()
			}
		})
	case kindRefused:
		s.mu.Lock()
		s.checked = false // ask about the account again before the next start
		s.mu.Unlock()
		res.reason, res.detail = ReasonRegistration, "EchoVRCE refused the server: "+ev.text
	case kindSignedOut:
		if s.byCode() {
			res.reason, res.detail = ReasonSignIn, ev.text
		}
	case kindNoGuild:
		s.logf("the host account has the server host role in none of the guilds: the server registers but gets no matches. Ask a guild's admin for the role")
	}
}

// follow reads the status file and keeps the state, match.json and
// match-history.json up to date.
func (s *Supervisor) follow(tr *match.Tracker) {
	ss, err := match.ReadServerStatus(s.serverStatusPath())
	if err != nil {
		return // not written yet
	}
	var cur *match.Session
	for _, sv := range ss.Servers {
		if sv.Session != nil && (cur == nil || sv.Port == s.o.Port) {
			cur = sv.Session
		}
	}
	if cur == nil {
		s.finish(tr)
		if st := s.Status(); st.State == status.StateInSession {
			s.update(func(st *status.Status) {
				st.State, st.Session, st.GameType, st.Map, st.Players = status.StateRegistered, "", "", "", 0
			})
		}
		return
	}
	if tr.Active() && tr.Session() != cur.Lobby {
		s.finish(tr)
	}
	tr.Observe(cur, time.Now())
	m := tr.Match()
	if st := s.Status(); st.Session != m.SessionID || st.Map != m.Map || st.GameType != m.GameType || st.Players != m.Players {
		s.update(func(st *status.Status) {
			if st.Session != m.SessionID {
				st.SessionsTotal++
			}
			if st.State != status.StateStopping {
				st.State = status.StateInSession
			}
			st.Session, st.GameType, st.Map, st.Players = m.SessionID, m.GameType, m.Map, m.Players
		})
	}
	if err := match.WriteMatch(s.o.Home, m); err != nil {
		s.logf("cannot write %s: %v", match.FileName, err)
	}
}

func (s *Supervisor) finish(tr *match.Tracker) {
	sum, ok := tr.Finish(time.Now())
	if !ok {
		return
	}
	if err := match.WriteMatch(s.o.Home, tr.Match()); err != nil {
		s.logf("cannot write %s: %v", match.FileName, err)
	}
	if match.IsLobby(sum.GameType) {
		return // a social lobby is no match
	}
	if err := match.AppendHistory(s.o.Home, sum); err != nil {
		s.logf("cannot write %s: %v", match.HistoryFile, err)
	}
}

// switchVersion ends the server once it is empty when another version is
// wanted now; the loop then starts that one.
func (s *Supervisor) switchVersion(running string) {
	_, want, err := s.resolve()
	if err != nil || want == running {
		return
	}
	if s.drain() {
		s.logf("Echo-RS %s is wanted now (running %s): switching once nobody plays here", want, running)
	}
}

// drain asks the server to take nobody new and end once it is empty; it
// reports whether it did so just now.
func (s *Supervisor) drain() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stdin == nil || s.drained {
		return false
	}
	_, err := io.WriteString(s.stdin, "drain\n")
	s.drained = err == nil
	return s.drained
}

func (s *Supervisor) heartbeat(ctx context.Context) {
	t := time.NewTicker(s.o.Heartbeat)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.update(func(*status.Status) {})
		}
	}
}

// Restart ends the running server now; the loop starts it again (at once if it
// was waiting to).
func (s *Supervisor) Restart() {
	s.mu.Lock()
	p := s.proc
	s.mu.Unlock()
	if p != nil {
		_ = p.Signal(syscall.SIGINT)
		return
	}
	select {
	case s.restart <- struct{}{}:
	default:
	}
}

func (s *Supervisor) readCommands(ctx context.Context) {
	sc := bufio.NewScanner(s.o.Commands)
	for sc.Scan() && ctx.Err() == nil {
		s.command(sc.Text())
	}
}

func (s *Supervisor) watchControl(ctx context.Context) {
	// A command left over from before this start is stale.
	_ = os.Remove(s.o.ControlFile)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		b, err := os.ReadFile(s.o.ControlFile)
		if err != nil {
			continue
		}
		_ = os.Remove(s.o.ControlFile)
		for _, line := range strings.Split(string(b), "\n") {
			s.command(line)
		}
	}
}

func (s *Supervisor) command(text string) {
	switch cmd := strings.ToLower(strings.TrimSpace(text)); cmd {
	case "":
	case "status":
		st := s.Status()
		s.logf("state=%s port=%d ip=%s version=%s players=%d sessions=%d restarts=%d %s", st.State, st.Port, st.PublicIP, st.RuntimeVersion, st.Players, st.SessionsTotal, st.Restarts, st.LastError)
	case "restart":
		s.logf("restart requested")
		s.Restart()
	case "drain":
		if s.drain() {
			s.logf("restarting once nobody plays here")
		} else {
			s.logf("nothing to do: the server isn't running or already waits to restart")
		}
	case "sign-out":
		if !s.byCode() {
			s.logf("this server signs in with the host's Discord ID and password; there is no sign-in of its own to drop")
			return
		}
		if err := auth.Unlink(s.o.Home); err != nil {
			s.logf("cannot drop the sign-in: %v", err)
			return
		}
		s.logf("signed out; restarting to ask for a new code")
		s.Restart()
	case "help":
		s.logf("commands: status, restart, drain (restart once nobody plays here), sign-out (sign in with another account), help (stop with the panel's stop button or Ctrl+C)")
	default:
		s.logf("unknown command %q (try: status, restart, drain, sign-out, help)", cmd)
	}
}
