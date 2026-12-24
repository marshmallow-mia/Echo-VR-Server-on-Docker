package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/core"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/docker"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/hostcfg"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/status"
)

// wizardAccountPage opens the wizard and moves past the welcome page.
func wizardAccountPage(t *testing.T) string {
	t.Helper()
	m := newModel(context.Background(), t.TempDir())
	m.startWizard()
	f := pump(m.form, m.form.Init())
	f = pump(f, func() tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEnter} })
	return f.View()
}

// pump feeds cmd's messages to the model until it is quiet. Commands that do
// not answer at once (cursor blinks, ticks) are dropped.
func pump(f *huh.Form, cmd tea.Cmd) *huh.Form {
	queue := run(cmd)
	for i := 0; i < 100 && len(queue) > 0; i++ {
		var msg tea.Msg
		var model huh.Model
		msg, queue = queue[0], queue[1:]
		model, cmd = f.Update(msg)
		f = model.(*huh.Form)
		queue = append(queue, run(cmd)...)
	}
	return f
}

func run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(20 * time.Millisecond):
		return nil
	}
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, run(c)...)
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

// The wizard says how servers sign in, uncut.
func TestWizardExplainsTheSignIn(t *testing.T) {
	v := ansi.Strip(wizardAccountPage(t))
	for _, want := range []string{"shows a link", "EchoVRCE host account.", "press c in the dashboard"} {
		if !strings.Contains(v, want) {
			t.Errorf("no %q in:\n%s", want, v)
		}
	}
}

func TestAccountScreen(t *testing.T) {
	m := newModel(context.Background(), t.TempDir())
	m.account = &accountInfo{discordID: "100000000000000001", username: "host"}
	if v := ansi.Strip(m.renderAccount()); !strings.Contains(v, "signed in as host") || !strings.Contains(v, "100000000000000001") {
		t.Errorf("screen:\n%s", v)
	}
	m.account = &accountInfo{err: auth.ErrBadCredentials}
	if v := ansi.Strip(m.renderAccount()); !strings.Contains(v, "did not accept") {
		t.Errorf("screen:\n%s", v)
	}
}

// The dashboard and the account screen show each waiting server's link.
func TestLinksAreShown(t *testing.T) {
	const url = "https://echovrce.com/login/device?code=TEST"
	m := newModel(context.Background(), t.TempDir())
	m.app = &core.App{Cfg: hostcfg.New(), Secrets: hostcfg.Secrets{}}
	m.servers = []core.Server{{Instance: hostcfg.Instance{Name: "evr-1", Port: 6792}, Container: &docker.Container{State: "running"},
		Status: &status.Status{State: status.StateAwaitingApproval, UpdatedAt: time.Now(), SignInURL: url, SignInExpires: time.Now().Add(5 * time.Minute)}}}
	if d := ansi.Strip(m.accountDetail()); !strings.Contains(d, "evr-1 waits for its sign-in") || !strings.Contains(d, url) {
		t.Errorf("detail: %q", d)
	}
	m.account = &accountInfo{servers: []core.SignIn{{Server: "evr-1", URL: url}, {Server: "evr-2", SignedIn: true, Username: "host"}}}
	if v := ansi.Strip(m.renderAccount()); !strings.Contains(v, url) || !strings.Contains(v, "evr-2  signed in as host") {
		t.Errorf("screen:\n%s", v)
	}
	m.servers[0].Status.State = status.StateRegistered
	if d := m.accountDetail(); d != "" {
		t.Errorf("detail: %q", d)
	}
}
