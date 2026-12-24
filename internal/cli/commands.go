package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/core"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/hostcfg"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
)

func initCmd(g *globals) *cobra.Command {
	var answersFile, regions, guilds, discordID string
	var passwordStdin bool
	var an core.Answers
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set up evr-docker: Echo-RS and servers",
		Long: `Sets up everything in one go. Without flags in a terminal, the TUI wizard opens.
For unattended installs pass --answers FILE (values may be ${ENV} references) or flags.

Each server shows a link the first time it starts: open it and approve the
server with your EchoVRCE host account (evr-docker account status lists them).
To register without links, pass the account's Discord ID and, on stdin, its
EchoVRCE password (not Discord's).

Example:
  evr-docker init --servers 2 --start
  echo "$PASSWORD" | evr-docker init --discord-id 1234 --password-stdin --servers 2 --start
  evr-docker init --servers 4 --regions eu-west --guilds 1234`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			n := cmd.Flags().NFlag()
			if answersFile == "" && n == 0 && TUI != nil && isTerminal() {
				return TUI(cmd.Context(), g.configDir)
			}
			if answersFile != "" {
				var err error
				if an, err = core.LoadAnswers(answersFile); err != nil {
					return err
				}
			}
			fl := cmd.Flags()
			if fl.Changed("regions") {
				an.Regions = splitList(regions)
			}
			if fl.Changed("guilds") {
				an.Guilds = splitList(guilds)
			}
			if fl.Changed("discord-id") != passwordStdin {
				return errors.New("--discord-id and --password-stdin go together")
			}
			if passwordStdin {
				p, err := readSecret("EchoVRCE password: ")
				if err != nil {
					return err
				}
				an.Account.DiscordID, an.Account.Password = discordID, p
			}
			if fl.Changed("servers") || answersFile == "" {
				an.Servers = initServers
			}
			if fl.Changed("start") || answersFile == "" {
				an.Start = initStart
			}
			progress := func(step, detail string) { g.say("[%s] %s", step, detail) }
			_, err := core.Init(cmd.Context(), g.configDir, an, progress)
			if err == nil {
				g.say("\nAll set. Check the servers with: evr-docker server ls")
			}
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&answersFile, "answers", "", "YAML answers file for an unattended setup")
	f.StringVar(&discordID, "discord-id", "", "Discord ID of the EchoVRCE host account")
	f.BoolVar(&passwordStdin, "password-stdin", false, "read the host account's EchoVRCE password from stdin")
	f.StringVar(&an.DataDir, "data-dir", "", "where Echo-RS versions and server data go (default /srv/echovr)")
	f.StringVar(&an.Project, "project", "", "container name prefix (default evr; only for several setups on one host)")
	f.StringVar(&an.Image, "image", "", "server image (default "+hostcfg.DefaultImage+")")
	f.StringVar(&an.BindIP, "bind-ip", "", "host address to publish game ports on (default: all)")
	f.StringVar(&an.PublicIP, "public-ip", "auto", `expected public IP ("auto" detects it)`)
	f.IntVar(&initServers, "servers", 1, "number of servers")
	f.IntVar(&an.FirstPort, "first-port", hostcfg.FirstPort, "first UDP game port")
	f.StringVar(&regions, "regions", "", "comma-separated regions")
	f.StringVar(&guilds, "guilds", "", "comma-separated guild IDs to host for (default: all hostable)")
	f.StringVar(&an.Runtime.Channel, "channel", "", "Echo-RS channel to follow: stable (default), beta or pinned")
	f.StringVar(&an.Runtime.Pinned, "pin", "", "Echo-RS version when --channel pinned")
	f.BoolVar(&initStart, "start", true, "start the servers at the end")
	return cmd
}

var (
	initServers int
	initStart   bool
)

func isTerminal() bool {
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func doctorCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "doctor", Short: "Check the host, account and ports",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := g.app()
			if err != nil && !errors.Is(err, hostcfg.ErrNotInitialized) {
				return err
			}
			checks := core.Doctor(cmd.Context(), a)
			failed := false
			for _, c := range checks {
				failed = failed || c.Level == core.Fail
			}
			err = g.print(checks, func(w io.Writer) {
				for _, c := range checks {
					mark := map[core.Level]string{core.OK: "✔", core.Warn: "!", core.Fail: "✘"}[c.Level]
					fmt.Fprintf(w, "%s %-14s %s\n", mark, c.Name, c.Detail)
					if c.Fix != "" && c.Level != core.OK {
						fmt.Fprintf(w, "  %-14s → %s\n", "", c.Fix)
					}
				}
			})
			if err == nil && failed {
				return errors.New("some checks failed")
			}
			return err
		},
	}
}

// stayOn keeps the servers on the version tag (core.App.StayOn) and gives
// them the pinned policy.
func stayOn(cmd *cobra.Command, g *globals, a *core.App, tag string) error {
	if err := a.StayOn(cmd.Context(), tag); err != nil {
		return err
	}
	g.say("Echo-RS %s is now current; servers switch after their current match", tag)
	if err := applyRuntime(cmd, g, a); err != nil {
		return err
	}
	g.say("they stay on it until you pick a channel again (`evr-docker runtime channel stable`)")
	return nil
}

// applyRuntime shows the runtime policy and gives the servers its
// environment (idle ones now, the rest once their match ends; it waits).
func applyRuntime(cmd *cobra.Command, g *globals, a *core.App) error {
	_, chs, _ := a.Channels(cmd.Context())
	g.say("Echo-RS: %s", a.RuntimePolicyText(chs))
	return a.ApplyRuntime(cmd.Context(), func(s string) { g.say("%s", s) })
}

func runtimeCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "runtime", Short: "Manage Echo-RS versions"}
	cmd.AddCommand(&cobra.Command{
		Use: "ls", Aliases: []string{"list"}, Short: "List available and installed versions",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			rts, lerr := a.Runtimes(cmd.Context())
			if lerr != nil {
				g.say("warning: cannot reach GitHub: %v", lerr)
			}
			names, chs, cerr := a.Channels(cmd.Context())
			if cerr != nil {
				g.say("warning: cannot read the channels: %v", cerr)
			}
			return g.print(rts, func(w io.Writer) {
				var rows [][]string
				for _, r := range rts {
					state := ""
					switch {
					case r.Current:
						state = "current"
					case r.Previous:
						state = "previous (rollback)"
					case r.Installed:
						state = "installed"
					}
					note := r.Blocked
					if r.Bad != "" {
						note = "rollout failed: " + r.Bad
					}
					published := ""
					if r.Remote != nil {
						published = r.Remote.Published.Format("2006-01-02")
					}
					rows = append(rows, []string{r.Tag, published, state, note})
				}
				g.table("VERSION\tPUBLISHED\tSTATE\tNOTE", rows)
				fmt.Fprintf(w, "\nRuntime: %s; updates: %s\n", a.RuntimePolicyText(chs), a.Cfg.Updates.Runtime)
				if len(names) > 0 {
					var list []string
					for _, n := range names {
						list = append(list, n+" "+chs[n])
					}
					fmt.Fprintf(w, "channels: %s\n", strings.Join(list, ", "))
				}
			})
		},
	})
	var use bool
	install := &cobra.Command{
		Use: "install [TAG]", Short: "Download and verify a version (default: what the channel wants)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			tag := ""
			if len(args) == 1 {
				tag = args[0]
			}
			inst, err := a.InstallRuntime(cmd.Context(), tag, use && tag == "")
			if err != nil {
				return err
			}
			g.say("installed Echo-RS %s ", inst.Tag)
			if use && tag != "" {
				return stayOn(cmd, g, a, inst.Tag)
			}
			if use {
				g.say("servers switch to it once nobody plays on them")
			}
			return nil
		},
	}
	install.Flags().BoolVar(&use, "use", false, "make it the current version (with TAG: and stay on it)")
	cmd.AddCommand(install)
	cmd.AddCommand(&cobra.Command{
		Use: "use TAG", Short: "Keep the servers on a version (installed if needed; they switch once nobody plays on them)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			return stayOn(cmd, g, a, args[0])
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "rollback", Short: "Go back to the previous version and stay on it",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			if _, err := a.StayOnPrevious(cmd.Context()); err != nil {
				return err
			}
			g.say("rolled back")
			return applyRuntime(cmd, g, a)
		},
	})
	// applyPolicy saves a runtime policy and gives the servers its
	// environment (idle ones now, the rest after their match).
	applyPolicy := func(cmd *cobra.Command, channel string) error {
		a, err := g.app()
		if err != nil {
			return err
		}
		if err := a.SetRuntimePolicy(channel, ""); err != nil {
			return err
		}
		if err := applyRuntime(cmd, g, a); err != nil {
			return err
		}
		g.say("`evr-docker update apply runtime` moves the servers to the channel's release now (else the next update check does, by updates.runtime)")
		return nil
	}
	cmd.AddCommand(&cobra.Command{
		Use: "channel NAME|pinned TAG", Short: "Choose the Echo-RS channel to follow (stable or beta) or pin a version",
		Args: cobra.RangeArgs(1, 2),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			names, _, _ := (&core.App{}).Channels(cmd.Context())
			return append(names, "pinned"), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] == "pinned" {
				if len(args) != 2 {
					return errors.New("pinned needs the version: evr-docker runtime channel pinned v0.8.4")
				}
				a, err := g.app()
				if err != nil {
					return err
				}
				return stayOn(cmd, g, a, args[1]) // now, as `runtime use` does
			} else if len(args) == 2 {
				return fmt.Errorf("only pinned takes a version")
			}
			return applyPolicy(cmd, args[0])
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "unmark TAG", Short: "Allow a version again whose rollout failed", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			if err := a.Store().Unmark(args[0]); err != nil {
				return err
			}
			g.say("Echo-RS %s may be used again (`evr-docker runtime use %s`)", args[0], args[0])
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "remove TAG", Short: "Delete an installed version that is not in use", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			return a.Store().Remove(args[0])
		},
	})
	return cmd
}

func accountCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "account", Short: "How the servers sign in to EchoVRCE",
		Long: "Each server signs in on its own: it shows a link the first time it starts and stays\nsigned in once you approved it with your EchoVRCE host account. With a stored Discord\nID and EchoVRCE password (account set) all servers use that account instead."}
	cmd.AddCommand(&cobra.Command{
		Use: "status", Aliases: []string{"ls"}, Short: "Show which servers are signed in, and the links to approve",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			acc := a.Secrets.Account()
			if acc.Password == "" {
				list, err := a.SignIns(cmd.Context())
				if err != nil {
					return err
				}
				return g.print(list, func(w io.Writer) {
					var rows [][]string
					for _, s := range list {
						rows = append(rows, []string{s.Server, s.Text()})
					}
					g.table("SERVER\tSIGN-IN", rows)
				})
			}
			res := struct {
				DiscordID string `json:"discord_id,omitempty"`
				Username  string `json:"username,omitempty"`
				SignedIn  bool   `json:"signed_in"`
				Error     string `json:"error,omitempty"`
			}{DiscordID: acc.DiscordID}
			name, err := core.CheckAccount(cmd.Context(), acc)
			if err != nil {
				res.Error = err.Error()
			} else {
				res.Username, res.SignedIn = name, true
			}
			return g.print(res, func(w io.Writer) {
				if res.SignedIn {
					fmt.Fprintf(w, "signed in as %s (Discord ID %s)\n", res.Username, res.DiscordID)
				} else {
					fmt.Fprintf(w, "%s\n", res.Error)
				}
			})
		},
	})
	var discordID string
	set := &cobra.Command{
		Use: "set", Short: "Sign all servers in with a Discord ID and EchoVRCE password", Args: cobra.NoArgs,
		Long:    "Checks the account with EchoVRCE, stores it (readable by root only) and gives it\nto the servers, each one after its current match. The password is asked for, or\nread from stdin when something is piped in.",
		Example: `  echo "$PASSWORD" | evr-docker account set --discord-id 1234`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			if discordID == "" {
				discordID = a.Secrets.Account().DiscordID
			}
			if err := auth.ValidDiscordID(discordID); err != nil {
				return fmt.Errorf("--discord-id: %w", err)
			}
			p, err := readSecret("EchoVRCE password: ")
			if err != nil {
				return err
			}
			_, err = a.SetAccount(cmd.Context(), auth.Account{DiscordID: discordID, Password: p}, func(s string) { g.say("%s", s) })
			return err
		},
	}
	set.Flags().StringVar(&discordID, "discord-id", "", "Discord ID of the host account (default: the stored one)")
	cmd.AddCommand(set)
	cmd.AddCommand(&cobra.Command{
		Use: "forget", Short: "Remove the stored account", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			if !g.confirm("Remove the stored EchoVRCE account? Each server then asks for a link to be approved.") {
				return errors.New("cancelled (use --yes)")
			}
			if err := a.ForgetAccount(); err != nil {
				return err
			}
			g.say("removed; running servers keep it until `evr-docker server apply`")
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "sign-out NAME...", Short: "Forget a server's own sign-in, so it asks for a new approval", Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			if !g.confirm("Sign out " + strings.Join(args, ", ") + "? Players on them are disconnected.") {
				return errors.New("cancelled (use --yes)")
			}
			for _, n := range args {
				if err := a.SignOut(cmd.Context(), n); err != nil {
					return fmt.Errorf("%s: %w", n, err)
				}
				g.say("%s: signed out; `evr-docker account status` shows its new link", n)
			}
			return nil
		},
	})
	return cmd
}

func configCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "config", Short: "Show or edit the configuration"}
	cmd.AddCommand(&cobra.Command{
		Use: "show", Short: "Print the configuration (secrets are not shown)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			if g.json {
				return g.print(a.Cfg, nil)
			}
			b, err := yaml.Marshal(a.Cfg)
			if err != nil {
				return err
			}
			fmt.Fprintf(g.out, "# %s\n%s", a.Cfg.Path(), b)
			for _, k := range []string{hostcfg.SecretDiscordID, hostcfg.SecretPassword, hostcfg.SecretWebhook} {
				state := "not set"
				if a.Secrets[k] != "" {
					state = "set"
				}
				fmt.Fprintf(g.out, "# secret %s: %s\n", k, state)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "edit", Short: "Open config.yaml in $EDITOR and validate it",
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := g.configDir + "/config.yaml"
			editor := os.Getenv("EDITOR")
			if editor == "" {
				editor = "nano"
			}
			c := exec.Command(editor, path)
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			if err := c.Run(); err != nil {
				return err
			}
			if _, err := hostcfg.Load(g.configDir); err != nil {
				return fmt.Errorf("the edited config is invalid: %w", err)
			}
			g.say("config ok; run `evr-docker server apply` to apply it")
			return nil
		},
	})
	return cmd
}

func exportCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "export", Short: "Export the setup for use without evr-docker"}
	var out string
	compose := &cobra.Command{
		Use: "compose", Short: "Write a docker-compose file equivalent to the running setup",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			b, err := a.Compose()
			if err != nil {
				return err
			}
			if out == "" || out == "-" {
				_, err = g.out.Write(b)
				return err
			}
			if err := os.WriteFile(out, b, 0o644); err != nil {
				return err
			}
			g.say("wrote %s", out)
			return nil
		},
	}
	compose.Flags().StringVarP(&out, "output", "o", "-", "file to write")
	cmd.AddCommand(compose)
	return cmd
}
