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

// The wizard says how servers sign in, uncut, and asks for no password.
func TestWizardExplainsTheSignIn(t *testing.T) {
	v := ansi.Strip(wizardAccountPage(t))
	if !strings.Contains(v, "Each server prints a link") || !strings.Contains(v, "The dashboard shows the links.") {
		t.Errorf("the note is cut:\n%s", v)
	}
	if strings.Contains(strings.ToLower(v), "password") {
		t.Errorf("the wizard asks for a password:\n%s", v)
	}
}

func TestAccountScreen(t *testing.T) {
	m := newModel(context.Background(), t.TempDir())
	m.account = &accountInfo{servers: []core.SignIn{
		{Server: "echo-1", SignedIn: true, Username: "host"},
		{Server: "echo-2", URL: "https://echovrce.com/device?code=TEST"},
		{Server: "echo-3"},
	}}
	v := ansi.Strip(m.renderAccount())
	for _, want := range []string{"signed in as host", "approve it at https://echovrce.com/device?code=TEST", "start it to get its link"} {
		if !strings.Contains(v, want) {
			t.Errorf("no %q in:\n%s", want, v)
		}
	}
}

// A server waiting for its code shows the link on the dashboard.
func TestDashboardShowsTheApprovalLink(t *testing.T) {
	m := newModel(context.Background(), t.TempDir())
	m.servers = []core.Server{{Instance: hostcfg.Instance{Name: "evr-1", Port: 6792},
		Container: &docker.Container{State: "running", Created: time.Now().Add(-time.Minute)},
		Status: &status.Status{State: status.StateAwaitingApproval, UpdatedAt: time.Now(),
			SignInURL: "https://echovrce.com/device?code=TEST", SignInExpires: time.Now().Add(5 * time.Minute)}}}
	m.refreshTable()
	row := strings.Join(m.table.Rows()[0], " ")
	if !strings.Contains(row, "approve code") || !strings.Contains(row, "https://echovrce.com/device?code=TEST") {
		t.Errorf("row: %s", row)
	}
	if d := m.approvalDetail(); !strings.Contains(d, "https://echovrce.com/device?code=TEST") || !strings.Contains(d, "host account") {
		t.Errorf("detail: %q", d)
	}
}
