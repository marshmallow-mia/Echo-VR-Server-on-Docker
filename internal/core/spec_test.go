package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/hostcfg"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/instance"
)

// A server's container has its own version and settings, only its UDP port, and
// the host's account, also one stored by evr-docker 2.x.
func TestSpec(t *testing.T) {
	cfg := hostcfg.New()
	cfg.DataDir = "/data"
	cfg.Defaults.Regions = []string{"euw"}
	a := &App{Dir: t.TempDir(), Cfg: cfg, Secrets: hostcfg.Secrets{"NEVR_PASSWORD": "old", "NEVR_DISCORD_ID": "1"}}
	s := a.spec(hostcfg.Instance{Name: "echo-1", Port: 6792, Settings: instance.Settings{Runtime: "v0.8.4", Guilds: []string{"5"}}})
	for _, want := range []string{"EVR_PORT=6792", "EVR_REGIONS=euw", "EVR_GUILDS=5", "EVR_VERSION=v0.8.4", "EVR_TICK_RATE=120", "EVR_DISCORD_ID=1", "EVR_PASSWORD=old"} {
		if !slices.Contains(s.Env, want) {
			t.Errorf("no %s in %q", want, s.Env)
		}
	}
	if all := strings.Join(s.Env, " "); strings.Contains(all, "NEVR") {
		t.Errorf("2.x names reached the container: %s", all)
	}
	cfg.Instances = []hostcfg.Instance{{Name: "echo-1", Port: 6792}}
	b, err := a.Compose()
	if err != nil || strings.Contains(string(b), "old") || !strings.Contains(string(b), "secrets.env") {
		t.Errorf("the compose file must take the password from secrets.env: %v\n%s", err, b)
	}
	if len(s.Ports) != 1 || s.Ports[0].Proto != "udp" || s.Ports[0].Port != 6792 {
		t.Errorf("ports %+v", s.Ports)
	}
	if !slices.Contains(s.Binds, "/data/echo-rs:/opt/echovr/echo-rs:ro") || !slices.Contains(s.Binds, "/data/instances/echo-1:/home/container") {
		t.Errorf("binds %q", s.Binds)
	}
}
