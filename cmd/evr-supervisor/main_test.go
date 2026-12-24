package main

import (
	"strings"
	"testing"
)

func setEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	base := map[string]string{"EVR_HOME": t.TempDir()}
	for _, k := range []string{"EVR_PORT", "SERVER_PORT", "EVR_REGIONS", "NEVR_REGIONS", "EVR_GUILDS", "NEVR_GUILDS", "EVR_TICK_RATE", "NEVR_TICK_RATE",
		"EVR_VERSION", "EVR_DISCORD_ID", "NEVR_DISCORD_ID", "EVR_PASSWORD", "NEVR_PASSWORD", "EVR_HTTP_URI", "NEVR_HTTP_URI", "EVR_SERVERDB_URI", "NEVR_SERVERDB_URI"} {
		base[k] = ""
	}
	for k, v := range kv {
		base[k] = v
	}
	for k, v := range base {
		t.Setenv(k, v)
	}
}

// The names of evr-docker 2.x still work, and a tick rate nEVR allowed is
// lowered to what Echo-RS runs.
func TestOldNames(t *testing.T) {
	setEnv(t, map[string]string{"SERVER_PORT": "6792", "NEVR_REGIONS": "euw, use", "NEVR_GUILDS": "1", "NEVR_TICK_RATE": "400", "NEVR_DISCORD_ID": "1", "NEVR_PASSWORD": "p"})
	o, err := options()
	if err != nil {
		t.Fatal(err)
	}
	if o.Port != 6792 || strings.Join(o.Regions, ",") != "euw,use" || strings.Join(o.Guilds, ",") != "1" || o.TickRate != 240 || o.Account.DiscordID != "1" || o.Account.Password != "p" {
		t.Errorf("%+v", o)
	}
}

func TestNewNamesWin(t *testing.T) {
	setEnv(t, map[string]string{"EVR_PORT": "6800", "SERVER_PORT": "6792", "EVR_REGIONS": "use", "NEVR_REGIONS": "euw"})
	if o, err := options(); err != nil || o.Port != 6800 || strings.Join(o.Regions, ",") != "use" || o.TickRate != 120 || o.Runtime != "current" {
		t.Errorf("%+v %v", o, err)
	}
}

func TestBadSettings(t *testing.T) {
	for _, kv := range []map[string]string{{}, {"EVR_PORT": "x"}, {"EVR_PORT": "6792", "EVR_TICK_RATE": "5"}, {"EVR_PORT": "6792", "EVR_VERSION": "newest"}} {
		setEnv(t, kv)
		if _, err := options(); err == nil {
			t.Errorf("%v accepted", kv)
		}
	}
}
