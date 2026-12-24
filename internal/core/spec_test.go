package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/internal/hostcfg"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/instance"
)

// A server's container has its own version and settings, only its UDP port, and
// no account: the sign-in is in its own directory.
func TestSpec(t *testing.T) {
	cfg := hostcfg.New()
	cfg.DataDir = "/data"
	cfg.Defaults.Regions = []string{"euw"}
	a := &App{Dir: t.TempDir(), Cfg: cfg, Secrets: hostcfg.Secrets{"NEVR_PASSWORD": "old", "NEVR_DISCORD_ID": "1"}}
	s := a.spec(hostcfg.Instance{Name: "echo-1", Port: 6792, Settings: instance.Settings{Runtime: "v0.8.4", Guilds: []string{"5"}}})
	for _, want := range []string{"EVR_PORT=6792", "EVR_REGIONS=euw", "EVR_GUILDS=5", "EVR_VERSION=v0.8.4", "EVR_TICK_RATE=120"} {
		if !slices.Contains(s.Env, want) {
			t.Errorf("no %s in %q", want, s.Env)
		}
	}
	if all := strings.Join(s.Env, " "); strings.Contains(all, "NEVR") || strings.Contains(all, "old") {
		t.Errorf("the old account reached the container: %s", all)
	}
	if len(s.Ports) != 1 || s.Ports[0].Proto != "udp" || s.Ports[0].Port != 6792 {
		t.Errorf("ports %+v", s.Ports)
	}
	if !slices.Contains(s.Binds, "/data/echo-rs:/opt/echovr/echo-rs:ro") || !slices.Contains(s.Binds, "/data/instances/echo-1:/home/container") {
		t.Errorf("binds %q", s.Binds)
	}
}
