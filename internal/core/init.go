package core

import (
	"context"
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/hostcfg"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/echors"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/instance"
)

// Answers drive a non-interactive setup (`evr-docker init --answers f.yaml`)
// and are what the TUI wizard fills in.
type Answers struct {
	Project   string   `yaml:"project,omitempty"`
	DataDir   string   `yaml:"data_dir,omitempty"`
	Image     string   `yaml:"image,omitempty"`
	BindIP    string   `yaml:"bind_ip,omitempty"`
	PublicIP  string   `yaml:"public_ip,omitempty"`
	Servers   int      `yaml:"servers"`
	FirstPort int      `yaml:"first_port,omitempty"`
	Regions   []string `yaml:"regions,omitempty"`
	Guilds    []string `yaml:"guilds,omitempty"`
	// Account is the EchoVRCE account the servers register with; empty keeps
	// the stored one.
	Account struct {
		DiscordID string `yaml:"discord_id,omitempty"`
		Password  string `yaml:"password,omitempty"`
	} `yaml:"account,omitempty"`
	Runtime struct {
		Channel string `yaml:"channel,omitempty"` // stable (default), beta or pinned
		Pinned  string `yaml:"pinned,omitempty"`
	} `yaml:"runtime"`
	Start bool `yaml:"start"`
	// Instances are added as-is (used by migrate to keep the old ports).
	Instances []hostcfg.Instance `yaml:"-"`
}

// LoadAnswers reads an answers file; values may be ${ENV} references.
func LoadAnswers(path string) (Answers, error) {
	var a Answers
	b, err := os.ReadFile(path)
	if err != nil {
		return a, err
	}
	if err := yaml.Unmarshal([]byte(os.ExpandEnv(string(b))), &a); err != nil {
		return a, fmt.Errorf("%s: %w", path, err)
	}
	return a, nil
}

// Validate checks answers before anything is changed.
func (an *Answers) Validate() error {
	var errs []error
	if an.Servers < 0 || an.Servers > 64 {
		errs = append(errs, errors.New("servers must be between 0 and 64"))
	}
	if acc := (auth.Account{DiscordID: an.Account.DiscordID, Password: an.Account.Password}); acc != (auth.Account{}) {
		if err := acc.Validate(); err != nil {
			errs = append(errs, err)
		}
	}
	if err := (instance.Settings{Regions: an.Regions, Guilds: an.Guilds}).Validate(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Init sets up evr-docker from answers. Every step can be re-run safely.
func Init(ctx context.Context, dir string, an Answers, progress func(step, detail string)) (*App, error) {
	say := func(step, detail string) {
		if progress != nil {
			progress(step, detail)
		}
	}
	if err := an.Validate(); err != nil {
		return nil, err
	}
	cfg, err := hostcfg.Load(dir)
	if errors.Is(err, hostcfg.ErrNotInitialized) {
		cfg, err = hostcfg.New(), nil
	}
	if err != nil {
		return nil, err
	}
	if an.DataDir != "" {
		cfg.DataDir = an.DataDir
	}
	if an.Project != "" {
		cfg.Project = an.Project
	}
	if an.Image != "" {
		cfg.Image = an.Image
	}
	cfg.BindIP = an.BindIP
	if an.PublicIP == "auto" {
		if ip, err := PublicIP(ctx); err == nil {
			cfg.PublicIP = ip
		}
	} else if an.PublicIP != "" {
		cfg.PublicIP = an.PublicIP
	}
	if an.Regions != nil {
		cfg.Defaults.Regions = an.Regions
	}
	if an.Guilds != nil {
		cfg.Defaults.Guilds = an.Guilds
	}
	if an.Runtime.Channel != "" {
		cfg.Runtime.Channel, cfg.Runtime.Pinned = echors.ChannelName(an.Runtime.Channel), an.Runtime.Pinned
	}
	sec, err := hostcfg.LoadSecrets(dir)
	if err != nil {
		return nil, err
	}
	if acc := (auth.Account{DiscordID: an.Account.DiscordID, Password: an.Account.Password}); acc.Complete() {
		sec.SetAccount(acc)
	}
	a := &App{Dir: dir, Cfg: cfg, Secrets: sec}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	if err := a.Save(); err != nil {
		return nil, err
	}
	say("Config", "saved to "+cfg.Path())

	say("Runtime", "installing Echo-RS")
	tag, err := a.EnsureRuntime(ctx)
	if err != nil {
		return a, err
	}
	say("Runtime", "Echo-RS "+tag)

	for _, in := range an.Instances {
		if _, exists := a.Cfg.Instance(in.Name); !exists {
			a.Cfg.Instances = append(a.Cfg.Instances, in)
		}
	}
	if err := a.Cfg.Validate(); err != nil {
		return a, err
	}
	if n := an.Servers - len(a.Cfg.Instances); n > 0 {
		if an.FirstPort != 0 && len(a.Cfg.Instances) == 0 {
			for i := 0; i < n; i++ {
				a.Cfg.Instances = append(a.Cfg.Instances, hostcfg.Instance{Name: fmt.Sprintf("echo-%d", i+1), Port: an.FirstPort + i})
			}
		} else if _, err := a.AddInstances(n, instance.Settings{}); err != nil {
			return a, err
		}
		if err := a.Save(); err != nil {
			return a, err
		}
	}
	if err := a.Save(); err != nil {
		return a, err
	}
	if an.Start {
		if _, err := a.Apply(ctx, false, func(s string) { say("Servers", s) }); err != nil {
			return a, err
		}
	}
	if !a.Secrets.Account().Complete() {
		say("Account", "none yet; "+SignInNote+". Set it with: evr-docker account set")
	}
	say("Done", fmt.Sprintf("%d server(s) configured", len(a.Cfg.Instances)))
	return a, nil
}
