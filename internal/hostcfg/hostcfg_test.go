package hostcfg

import (
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOldRuntimeAutoUpdateMoves(t *testing.T) {
	for _, c := range []struct{ auto, want string }{{"true", "auto"}, {"false", "notify"}} {
		dir := t.TempDir()
		old := "version: 1\nproject: evr\ndata_dir: /srv/echovr\nuid: 999\ninstances: []\nruntime:\n    channel: pre\n    auto_update: " + c.auto + "\n    check_hours: 3\n"
		os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(old), 0o644)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Updates.Runtime != c.want || cfg.Updates.CheckHours != 3 || cfg.Updates.Self != "notify" {
			t.Errorf("auto_update %s → %+v", c.auto, cfg.Updates)
		}
		if err := cfg.Save(dir); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "config.yaml"))
		if strings.Contains(string(b), "auto_update") || !strings.Contains(string(b), "runtime: "+c.want) {
			t.Errorf("saved:\n%s", b)
		}
	}
}

func TestBadUpdateSettingsRejected(t *testing.T) {
	cfg := New()
	cfg.Updates.Self, cfg.Updates.Window = "sometimes", "4-6"
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "updates.self") || !strings.Contains(err.Error(), "updates.window") {
		t.Errorf("got %v", err)
	}
}

// A 2.x config keeps its servers, ports, regions and guilds; what was nEVR's
// (its versions, its image, higher tick rates) moves to Echo-RS.
func TestVersion2ConfigMoves(t *testing.T) {
	SetVersion("3.0.0")
	dir := t.TempDir()
	old := `version: 1
project: evr
data_dir: /srv/echovr
image: ` + ImageRepo + `:2.3.1
bind_ip: 192.0.2.1
uid: 999
defaults:
    regions: [euw]
    guilds: ["1"]
    tick_rate: 400
    empty_ttl: 60
    publisher_lock: echovrce
    runtime: current
instances:
    - name: echo-1
      port: 6792
    - name: arena
      port: 6800
      disabled: true
      guilds: ["2", "3"]
      runtime: v6.17.0
runtime:
    updater: evr-docker
    channel: pinned
    pinned: v6.17.0
updates:
    self: auto
    game: auto
    runtime: "off"
metrics:
    listen: ""
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(old), 0o644)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(dir); err != nil {
		t.Fatal(err)
	}
	if cfg, err = Load(dir); err != nil { // and again from the new file
		t.Fatal(err)
	}
	if cfg.Version != ConfigVersion || cfg.Runtime != (RuntimePolicy{Channel: "stable"}) || cfg.Image != DefaultImage {
		t.Errorf("version %d runtime %+v image %s", cfg.Version, cfg.Runtime, cfg.Image)
	}
	if cfg.BindIP != "192.0.2.1" || cfg.Updates.Self != "auto" || cfg.Updates.Runtime != "off" {
		t.Errorf("bind %s updates %+v", cfg.BindIP, cfg.Updates)
	}
	if len(cfg.Instances) != 2 {
		t.Fatalf("instances %+v", cfg.Instances)
	}
	a, b := cfg.Effective(cfg.Instances[0]), cfg.Effective(cfg.Instances[1])
	if cfg.Instances[0].Port != 6792 || strings.Join(a.Regions, ",") != "euw" || strings.Join(a.Guilds, ",") != "1" || a.TickRate != 240 || a.Runtime != "current" {
		t.Errorf("echo-1: %+v", a)
	}
	if in := cfg.Instances[1]; in.Port != 6800 || !in.Disabled || strings.Join(b.Guilds, ",") != "2,3" || b.Runtime != "current" {
		t.Errorf("arena: %+v %+v", in, b)
	}
}

// A pin made with Echo-RS stays.
func TestPinStays(t *testing.T) {
	dir := t.TempDir()
	cfg := New()
	cfg.Runtime = RuntimePolicy{Channel: "pinned", Pinned: "v0.8.4"}
	if err := cfg.Save(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(dir); err != nil || got.Runtime != cfg.Runtime {
		t.Errorf("%+v %v", got.Runtime, err)
	}
}

// The account of evr-docker 2.x keeps working, and a new one replaces it.
func TestAccount(t *testing.T) {
	s := Secrets{"NEVR_HTTP_KEY": "k", "NEVR_PASSWORD": "p", "NEVR_DISCORD_ID": "1"}
	if env := strings.Join(s.GameEnv(), " "); env != "EVR_DISCORD_ID=1 EVR_PASSWORD=p" {
		t.Errorf("env %s", env)
	}
	s.SetAccount(auth.Account{DiscordID: "2", Password: "q"})
	if env := strings.Join(s.GameEnv(), " "); env != "EVR_DISCORD_ID=2 EVR_PASSWORD=q" || s["NEVR_PASSWORD"] != "" {
		t.Errorf("env %s, %v", env, s)
	}
	s.SetAccount(auth.Account{})
	if len(s.GameEnv()) != 0 {
		t.Errorf("env %v", s.GameEnv())
	}
}
