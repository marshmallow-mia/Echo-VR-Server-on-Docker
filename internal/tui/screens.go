package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/agent"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/core"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/hostcfg"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/echors"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/instance"
	ui "github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/tui"
)

// showForm opens a huh form; onSubmit runs when it is completed.
func (m *model) showForm(f *huh.Form, back screen, onSubmit func() tea.Cmd) tea.Cmd {
	m.form = f.WithTheme(huh.ThemeFunc(huh.ThemeCharm)).WithWidth(min(max(m.width-4, 40), 90)).WithShowHelp(true)
	m.screen, m.back, m.onSubmit = scrForm, back, onSubmit
	return m.form.Init()
}

func (m *model) updateForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == "esc" && m.app != nil {
		m.screen, m.form = m.back, nil
		return m, nil
	}
	next, cmd := m.form.Update(msg)
	if f, ok := next.(*huh.Form); ok {
		m.form = f
	}
	switch m.form.State {
	case huh.StateCompleted:
		submit := m.onSubmit
		m.form, m.screen = nil, m.back
		return m, tea.Batch(cmd, submit())
	case huh.StateAborted:
		if m.app == nil {
			return m, tea.Quit
		}
		m.form, m.screen = nil, m.back
	}
	return m, cmd
}

func intRange(lo, hi int) func(string) error {
	return func(s string) error {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < lo || n > hi {
			return fmt.Errorf("enter a number from %d to %d", lo, hi)
		}
		return nil
	}
}

// startWizard opens the first-run setup.
func (m *model) startWizard() {
	an := &core.Answers{}
	an.PublicIP = "auto"
	servers, firstPort, regions := "2", strconv.Itoa(hostcfg.FirstPort), ""
	bindChoices := []huh.Option[string]{huh.NewOption("all addresses (0.0.0.0)", "")}
	for _, ip := range core.HostIPs() {
		bindChoices = append(bindChoices, huh.NewOption(ip, ip))
	}
	f := huh.NewForm(
		huh.NewGroup(
			huh.NewNote().Title("Welcome to evr-docker").Description(
				"This sets up Echo VR dedicated servers with Echo-RS on this host.\n"+
					"No game files are needed.\n\n"+
					"Everything can be changed later, here or with the evr-docker command."),
		),
		huh.NewGroup(
			huh.NewNote().Title("Sign-in").Description(
				"Each server shows a link the first time it starts: open it and\n"+
					"approve the server with your EchoVRCE host account.\n\n"+
					"To use a Discord ID and EchoVRCE password for all servers\n"+
					"instead, press c in the dashboard afterwards."),
		),
		huh.NewGroup(
			huh.NewInput().Title("How many servers?").Value(&servers).Validate(intRange(0, 64)),
			huh.NewInput().Title("First UDP port").Description("Servers use consecutive ports from here. Forward them 1:1 (same numbers) if the host is behind NAT.").
				Value(&firstPort).Validate(intRange(1024, 65000)),
			huh.NewSelect[string]().Title("Publish ports on").Options(bindChoices...).Value(&an.BindIP),
			huh.NewInput().Title("Regions (optional)").Description("Comma-separated, e.g. euw. Leave empty for the backend's default.").Value(&regions),
		).Title("Servers"),
		huh.NewGroup(
			huh.NewConfirm().Title("Start the servers when setup is done?").Value(&an.Start).Affirmative("Yes").Negative("No"),
		),
	)
	an.Start = true
	m.form = f.WithTheme(huh.ThemeFunc(huh.ThemeCharm)).WithShowHelp(true).WithWidth(90)
	m.screen, m.back = scrForm, scrDashboard
	m.onSubmit = func() tea.Cmd {
		an.Servers, _ = strconv.Atoi(servers)
		an.FirstPort, _ = strconv.Atoi(firstPort)
		an.Regions = splitList(regions)
		var app *core.App
		return m.run("Setting up evr-docker", func(ctx context.Context, say func(string)) error {
			a, err := core.Init(ctx, m.dir, *an, func(step, detail string) { say(step + ": " + detail) })
			app = a
			return err
		}, func() tea.Cmd {
			m.app = app
			return m.loadServers()
		})
	}
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (m *model) addForm() tea.Cmd {
	count, regions := "1", strings.Join(m.app.Cfg.Defaults.Regions, ",")
	f := huh.NewForm(huh.NewGroup(
		huh.NewInput().Title("Add how many servers?").Description("They get the next free names and ports.").Value(&count).Validate(intRange(1, 32)),
		huh.NewInput().Title("Regions (optional)").Description("Empty uses the defaults.").Value(&regions),
	).Title("Add servers"))
	app := m.app
	return m.showForm(f, scrDashboard, func() tea.Cmd {
		n, _ := strconv.Atoi(count)
		var set instance.Settings
		if r := splitList(regions); strings.Join(r, ",") != strings.Join(app.Cfg.Defaults.Regions, ",") {
			set.Regions = r
		}
		return m.run(fmt.Sprintf("Adding %d server(s)", n), func(ctx context.Context, say func(string)) error {
			added, err := app.AddInstances(n, set)
			if err != nil {
				return err
			}
			for _, in := range added {
				say(fmt.Sprintf("added %s on port %d", in.Name, in.Port))
			}
			if err := app.Save(); err != nil {
				return err
			}
			_, err = app.Apply(ctx, false, say)
			return err
		}, nil)
	})
}

func (m *model) editForm(name string) tea.Cmd {
	in, _ := m.app.Cfg.Instance(name)
	port := strconv.Itoa(in.Port)
	regions, guilds := strings.Join(in.Settings.Regions, ","), strings.Join(in.Settings.Guilds, ",")
	tick := ""
	if in.Settings.TickRate != 0 {
		tick = strconv.Itoa(in.Settings.TickRate)
	}
	runtime, enabled := in.Settings.Runtime, !in.Disabled
	if runtime == "" {
		runtime = "current"
	}
	rtOpts := []huh.Option[string]{huh.NewOption("follow the host's current version", "current")}
	if list, err := m.app.Store().List(); err == nil {
		for _, r := range list {
			rtOpts = append(rtOpts, huh.NewOption("pin to "+r.Tag, r.Tag))
		}
	}
	f := huh.NewForm(huh.NewGroup(
		huh.NewInput().Title("UDP port").Value(&port).Validate(intRange(1024, 65535)),
		huh.NewInput().Title("Regions").Description("Comma-separated; empty uses the defaults ("+orDash(strings.Join(m.app.Cfg.Defaults.Regions, ","))+").").Value(&regions),
		huh.NewInput().Title("Guilds").Description("Guild IDs to host for; empty means all guilds the account may host.").Value(&guilds),
		huh.NewInput().Title("Tick rate (Hz)").Description("Empty uses the default ("+strconv.Itoa(m.app.Cfg.Defaults.TickRate)+").").Value(&tick).Validate(func(s string) error {
			if s == "" {
				return nil
			}
			return intRange(10, instance.MaxTickRate)(s)
		}),
		huh.NewSelect[string]().Title("Echo-RS").Options(rtOpts...).Value(&runtime),
		huh.NewConfirm().Title("Enabled").Value(&enabled),
	).Title("Edit " + name))
	app := m.app
	return m.showForm(f, scrDashboard, func() tea.Cmd {
		in, ok := app.Cfg.Instance(name)
		if !ok {
			return nil
		}
		in.Port, _ = strconv.Atoi(port)
		in.Settings.Regions, in.Settings.Guilds = nilIfEmpty(splitList(regions)), nilIfEmpty(splitList(guilds))
		in.Settings.TickRate, _ = strconv.Atoi(tick)
		in.Settings.Runtime = runtime
		if runtime == "current" {
			in.Settings.Runtime = ""
		}
		in.Disabled = !enabled
		return m.run("Updating "+name, func(ctx context.Context, say func(string)) error {
			if err := app.Save(); err != nil {
				return err
			}
			_, err := app.Apply(ctx, false, say)
			return err
		}, nil)
	})
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

// Runtime screen.

func (m *model) loadRuntimes() tea.Cmd {
	app := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 20*time.Second)
		defer cancel()
		list, err := app.Runtimes(ctx)
		names, versions, _ := app.Channels(ctx)
		return runtimesMsg{list: list, err: err, channels: names, versions: versions}
	}
}

func (m *model) refreshRuntimes() {
	rows := make([]table.Row, 0, len(m.runtimes))
	for _, r := range m.runtimes {
		state := "available"
		switch {
		case r.Current:
			state = "● current"
		case r.Previous:
			state = "previous (rollback)"
		case r.Installed:
			state = "installed"
		}
		note := r.Blocked
		if r.Bad != "" {
			note = "rollout failed: " + r.Bad
		}
		pub := ""
		if r.Remote != nil {
			pub = r.Remote.Published.Format("2006-01-02")
		}
		rows = append(rows, table.Row{r.Tag, pub, state, note})
	}
	m.rtTable.SetRows(rows)
}

func (m *model) updateRuntime(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		var cmd tea.Cmd
		m.rtTable, cmd = m.rtTable.Update(msg)
		return m, cmd
	}
	app := m.app
	var sel *core.RuntimeInfo
	if i := m.rtTable.Cursor(); i >= 0 && i < len(m.runtimes) {
		sel = &m.runtimes[i]
	}
	switch k.String() {
	case "esc", "q":
		m.screen = scrDashboard
		return m, m.loadServers()
	case "enter", "i":
		if sel == nil {
			return m, nil
		}
		if sel.Blocked != "" {
			m.setFlash(sel.Tag+": "+sel.Blocked, true)
			return m, nil
		}
		return m, m.stayOn(sel.Tag, false)
	case "x":
		if sel == nil || !sel.Installed {
			return m, nil
		}
		tag := sel.Tag
		m.ask("Delete "+tag+" from this host?", func() tea.Cmd {
			return func() tea.Msg {
				if err := app.Store().Remove(tag); err != nil {
					return flashMsg{err.Error(), true}
				}
				return tea.Batch(func() tea.Msg { return flashMsg{tag + " deleted", false} }, m.loadRuntimes())()
			}
		})
	case "m":
		if sel == nil || sel.Bad == "" {
			return m, nil
		}
		tag := sel.Tag
		return m, func() tea.Msg {
			if err := app.Store().Unmark(tag); err != nil {
				return flashMsg{err.Error(), true}
			}
			return tea.Batch(func() tea.Msg { return flashMsg{tag + " may be used again (enter uses it)", false} }, m.loadRuntimes())()
		}
	case "u":
		pol := app.Policy()
		return m, m.run("Checking for a newer Echo-RS", func(ctx context.Context, say func(string)) error {
			cur, target, available, err := agent.Updater(app, nil).Check(ctx, pol)
			if err != nil {
				return err
			}
			if !available {
				say("up to date (" + cur + ", channel " + pol.Channel + ")")
				return nil
			}
			say(fmt.Sprintf("%s is available (current %s): trying it on an idle server first", target.Tag, cur))
			res, err := agent.Updater(app, say).Run(ctx, pol)
			if err != nil {
				return err
			}
			say(fmt.Sprintf("%s: %s → %s %s", res.Action, res.From, res.To, res.Detail))
			return nil
		}, func() tea.Cmd { m.screen = scrRuntime; return m.loadRuntimes() })
	case "b":
		prev := app.Store().Previous()
		if prev == "" {
			m.setFlash("no previous version to roll back to", true)
			return m, nil
		}
		return m, m.stayOn(prev, true)
	case "c":
		channel, pinned := app.Cfg.Runtime.Channel, app.Cfg.Runtime.Pinned
		auto := app.Cfg.Updates.Runtime == "auto"
		names := m.channels
		if len(names) == 0 {
			names = []string{echors.DefaultChannel} // GitHub couldn't be read
		}
		var chOpts []huh.Option[string]
		for _, n := range names {
			label := n
			if v := m.chVersions[n]; v != "" {
				label += ": Echo-RS " + v
			}
			chOpts = append(chOpts, huh.NewOption(label, n))
		}
		if channel != "pinned" && !slices.Contains(names, channel) {
			chOpts = append(chOpts, huh.NewOption(channel, channel))
		}
		chOpts = append(chOpts, huh.NewOption("one version: stay on it", "pinned"))
		if pinned == "" {
			pinned = app.Store().Current()
		}
		f := huh.NewForm(
			huh.NewGroup(
				huh.NewSelect[string]().Title("Echo-RS channel").Description("stable: the newest full release. beta: the newest of any kind. Or one version.").Options(chOpts...).Value(&channel),
				huh.NewConfirm().Title("Update automatically?").Description("Needs the background service (More → Discord alerts and the background service).").Value(&auto),
			).Title("Runtime updates"),
			huh.NewGroup(
				huh.NewSelect[string]().Title("Version").Description("The servers stay on it until you pick a channel again.").
					Options(versionOptions(core.Pickable(m.runtimes), m.chVersions, app.Store().Current(), pinned)...).Value(&pinned),
			).WithHideFunc(func() bool { return channel != "pinned" }),
		)
		return m, m.showForm(f, scrRuntime, func() tea.Cmd {
			if channel != "pinned" {
				pinned = ""
			}
			app.Cfg.Updates.Runtime = "notify"
			if auto {
				app.Cfg.Updates.Runtime = "auto"
			}
			return m.run("Saving the runtime settings", func(ctx context.Context, say func(string)) error {
				var err error
				if channel == "pinned" {
					if _, gerr := app.Store().Get(pinned); gerr != nil {
						say("downloading and verifying " + pinned)
					}
					err = app.StayOn(ctx, pinned)
				} else {
					err = app.SetRuntimePolicy(channel, "")
				}
				if err != nil {
					return err
				}
				say("Echo-RS: " + app.RuntimePolicyText(m.chVersions))
				return app.ApplyRuntime(ctx, say)
			}, func() tea.Cmd { m.screen = scrRuntime; return m.loadRuntimes() })
		})
	}
	var cmd tea.Cmd
	m.rtTable, cmd = m.rtTable.Update(msg)
	return m, cmd
}

// stayOn keeps the servers on tag (core.App.StayOn): installs it if needed,
// makes it current, pins the policy to it and applies the servers.
func (m *model) stayOn(tag string, rollback bool) tea.Cmd {
	app := m.app
	title := "Staying on Echo-RS " + tag
	if rollback {
		title = "Rolling back to Echo-RS " + tag
	}
	return m.run(title, func(ctx context.Context, say func(string)) error {
		if _, err := app.Store().Get(tag); err != nil {
			say("downloading and verifying " + tag)
		}
		if err := app.StayOn(ctx, tag); err != nil {
			return err
		}
		say("now current: servers switch to it once nobody plays on them")
		say("they stay on it until you pick a channel again (c)")
		return app.ApplyRuntime(ctx, say)
	}, func() tea.Cmd { m.screen = scrRuntime; return m.loadRuntimes() })
}

// versionOptions are the version picker's choices: tags newest first,
// labelled with the channels that name them and whether one is current.
// pinned stays a choice when the list doesn't have it (GitHub unreachable).
func versionOptions(tags []string, channels map[string]string, current, pinned string) []huh.Option[string] {
	if pinned != "" && !slices.Contains(tags, pinned) {
		tags = append([]string{pinned}, tags...)
	}
	var opts []huh.Option[string]
	for _, t := range tags {
		opts = append(opts, huh.NewOption(echors.PickLabel(t, channels, current), t))
	}
	return opts
}

func (m *model) renderRuntime() string {
	policy := m.app.RuntimePolicyText(m.chVersions)
	auto := m.app.Cfg.Updates.Runtime == "auto"
	if auto && agent.ServiceInstalled() {
		policy += ", automatic updates on"
	} else if auto {
		policy += ", automatic updates need the background service (More → Discord alerts and the background service)"
	} else {
		policy += ", automatic updates off"
	}
	body := m.rtTable.View()
	if m.runtimes == nil {
		body = m.spin.View() + " checking GitHub …"
	}
	return m.header() + "  " + ui.Bold.Render("Echo-RS") + "\n\n" + body + "\n\n" + ui.Subtle.Render(policy) + "\n" +
		ui.Subtle.Render("Servers pick up a new current version once nobody plays on them, so no match is cut short.") + "\n" +
		m.footer(ui.K("enter", "stay on this version"), ui.K("b", "roll back and stay"), ui.K("x", "delete"), ui.K("m", "allow a failed one again"), ui.K("u", "check for updates"), ui.K("c", "update settings"), ui.K("esc", "back"))
}

// Account screen.

func (m *model) openAccount() tea.Cmd {
	m.screen, m.account = scrAccount, nil
	return m.loadAccount()
}

func (m *model) loadAccount() tea.Cmd {
	app := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 20*time.Second)
		defer cancel()
		info := &accountInfo{}
		if app.Secrets.Account().Password == "" {
			info.servers, info.err = app.SignIns(ctx)
			return accountMsg(info)
		}
		info.discordID = app.Secrets.Account().DiscordID
		info.username, info.err = core.CheckAccount(ctx, app.Secrets.Account())
		return accountMsg(info)
	}
}

func (m *model) updateAccount(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "esc", "q":
		m.screen = scrDashboard
		return m, m.loadServers()
	case "r":
		return m, m.openAccount()
	case "p":
		return m, m.accountForm()
	}
	return m, nil
}

// accountForm asks for the account and stores it once EchoVRCE takes it.
func (m *model) accountForm() tea.Cmd {
	app := m.app
	acc := auth.Account{DiscordID: app.Secrets.Account().DiscordID}
	f := huh.NewForm(huh.NewGroup(
		huh.NewInput().Title("Discord ID").Description("Discord: Developer Mode on, then Copy User ID.").Value(&acc.DiscordID).Validate(auth.ValidDiscordID),
		huh.NewInput().Title("EchoVRCE password").Description("The password of your EchoVRCE account, not Discord's.").
			EchoMode(huh.EchoModePassword).Value(&acc.Password).Validate(notEmpty("the password")),
	).Title("EchoVRCE account"))
	return m.showForm(f, scrAccount, func() tea.Cmd {
		return m.run("Signing in", func(ctx context.Context, say func(string)) error {
			_, err := app.SetAccount(ctx, acc, say)
			return err
		}, func() tea.Cmd { return m.openAccount() })
	})
}

func notEmpty(what string) func(string) error {
	return func(s string) error {
		if s == "" {
			return errors.New("enter " + what)
		}
		return nil
	}
}

func (m *model) renderAccount() string {
	var b strings.Builder
	b.WriteString(m.header() + "  " + ui.Bold.Render("EchoVRCE account") + "\n\n")
	switch a := m.account; {
	case a == nil:
		b.WriteString(m.spin.View() + " asking EchoVRCE …\n")
	case a.err != nil:
		b.WriteString(ui.Error.Render(m.wrap(a.err.Error(), 0)) + "\n")
	case a.discordID == "":
		if len(a.servers) == 0 {
			b.WriteString("No servers yet.\n")
		}
		for _, s := range a.servers {
			style := ui.Warning
			if s.SignedIn {
				style = ui.Success
			}
			b.WriteString(ui.Bold.Render(s.Server) + "  " + style.Render(s.Text()) + "\n")
		}
	default:
		b.WriteString(ui.Success.Render("signed in as "+a.username) + ui.Subtle.Render("  Discord ID "+a.discordID) + "\n")
	}
	b.WriteString("\n" + ui.Subtle.Render(m.wrap("How it works: "+core.SignInNote+".", 0)) + "\n")
	b.WriteString(m.footer(ui.K("p", "use a password"), ui.K("r", "check again"), ui.K("esc", "back")))
	return b.String()
}

// Doctor screen.

func (m *model) loadChecks() tea.Cmd {
	app := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
		defer cancel()
		return checksMsg(core.Doctor(ctx, app))
	}
}

func (m *model) renderDoctor() string {
	body := m.spin.View() + " checking …"
	if m.checks != nil {
		var cs []ui.Check
		for _, c := range m.checks {
			fix := c.Fix
			if key, ok := doctorKeys[c.Name]; ok && strings.HasPrefix(fix, "evr-docker ") {
				fix = key
			}
			cs = append(cs, ui.Check{Name: c.Name, Level: c.Result, Detail: c.Detail, Fix: fix})
		}
		body = ui.Checks(cs)
	}
	return m.header() + "  " + ui.Bold.Render("doctor") + "\n\n" + body + "\n" + m.footer(ui.K("r", "run again"), ui.K("u", "Echo-RS"), ui.K("c", "sign-ins"), ui.K("esc", "back"))
}

// doctorKeys replace the CLI fixes of some checks with what to press here.
var doctorKeys = map[string]string{
	"runtime": "press u and install a version",
	"account": "press c to set the account",
}
