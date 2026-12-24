// evr-supervisor is the entrypoint of the Echo VR server image. It is
// configured through environment variables so that plain Docker, compose and
// Pterodactyl eggs can all drive it.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/auth"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/echors"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/instance"
	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/supervisor"
)

var version = "dev"

const usage = `evr-supervisor runs one Echo VR game server (Echo-RS).

It registers with EchoVRCE with the host account's Discord ID and EchoVRCE
password.

Environment:
  EVR_PORT / SERVER_PORT   UDP game port, published 1:1 (required)
  EVR_DISCORD_ID           the host account's Discord ID (required for EchoVRCE)
  EVR_PASSWORD             its EchoVRCE password, not Discord's (required for EchoVRCE)
  EVR_INSTANCE             instance name (default: hostname)
  EVR_HOME / HOME          writable instance directory
  EVR_REGIONS, EVR_GUILDS  comma-separated lists (optional)
  EVR_TICK_RATE            frames a second, 10-240 (120)
  EVR_VERSION              Echo-RS release like v0.8.4, or "current" (default)
  EVR_STORE_DIR            directory with one folder per release (default /opt/echovr/echo-rs;
                           the image's own release is used when it has none)
  EVR_ALLOCATE_ONLY        1 keeps the server out of public matchmaking
  EVR_BACKEND              "echovrce" (default), or "builtin" for a LAN without EchoVRCE
  EVR_SERVERDB_URI, EVR_HTTP_URI   other addresses than EchoVRCE's
  EVR_EXTRA_ARGS           more Echo-RS options, separated by spaces
  EVR_REGISTER_TIMEOUT     seconds until an unregistered server is restarted (180)
  EVR_LOG                  "default" hides Echo-RS's debug lines, "all" shows everything

The NEVR_* names of evr-docker 2.x still work for the settings that remain.
`

func main() {
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	showVersion := flag.Bool("version", false, "print the version and exit")
	check := flag.Bool("check", false, "validate the configuration and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	opts, err := options()
	if err == nil && *check {
		fmt.Printf("[evr] configuration ok: instance %s, port %d\n", opts.Instance, opts.Port)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err != nil {
		// Stay up so Docker or Wings do not restart us in a tight loop; the
		// message is visible in the console until the settings are fixed.
		fmt.Printf("[evr] configuration error: %v\n", err)
		if *check {
			os.Exit(2)
		}
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				fmt.Printf("[evr] configuration error: %v (fix it and restart)\n", err)
			}
		}
	}
	fmt.Printf("[evr] evr-supervisor %s\n", version)
	s, err := supervisor.New(opts)
	if err != nil {
		fmt.Printf("[evr] %v\n", err)
		os.Exit(2)
	}
	_ = s.Run(ctx)
}

func options() (supervisor.Options, error) {
	home := env("/home/container", "EVR_HOME", "HOME")
	o := supervisor.Options{
		Instance:     env(hostname(), "EVR_INSTANCE"),
		Home:         home,
		StoreDir:     env("/opt/echovr/echo-rs", "EVR_STORE_DIR"),
		BundledDir:   env("/usr/local/lib/echo-rs", "EVR_BUNDLED_DIR"),
		Runtime:      env(echors.CurrentLink, "EVR_VERSION"),
		Backend:      env(supervisor.BackendEchoVRCE, "EVR_BACKEND"),
		Upstream:     env("", "EVR_SERVERDB_URI", "NEVR_SERVERDB_URI"),
		Regions:      list("EVR_REGIONS", "NEVR_REGIONS"),
		Guilds:       list("EVR_GUILDS", "NEVR_GUILDS"),
		AllocateOnly: env("", "EVR_ALLOCATE_ONLY") == "1",
		ExtraArgs:    strings.Fields(env("", "EVR_EXTRA_ARGS")),
		Account:      auth.Account{DiscordID: env("", "EVR_DISCORD_ID", "NEVR_DISCORD_ID"), Password: env("", "EVR_PASSWORD", "NEVR_PASSWORD")},
		Auth:         &auth.Client{HTTPURI: env(auth.DefaultHTTPURI, "EVR_HTTP_URI", "NEVR_HTTP_URI")},
		Commands:     os.Stdin,
		ControlFile:  filepath.Join(home, "control"),
	}
	var err error
	if o.Port, err = intEnv(0, "EVR_PORT", "SERVER_PORT"); err != nil {
		return o, err
	}
	if o.Port == 0 {
		return o, fmt.Errorf("no game port: set EVR_PORT (or SERVER_PORT)")
	}
	if o.TickRate, err = intEnv(instance.DefaultTickRate, "EVR_TICK_RATE", "NEVR_TICK_RATE"); err != nil {
		return o, err
	}
	if o.TickRate > instance.MaxTickRate {
		fmt.Printf("[evr] tick rate %d is more than Echo-RS runs: using %d\n", o.TickRate, instance.MaxTickRate)
		o.TickRate = instance.MaxTickRate
	}
	set := instance.Settings{Regions: o.Regions, Guilds: o.Guilds, TickRate: o.TickRate, Runtime: o.Runtime}
	if err := set.Validate(); err != nil {
		return o, err
	}
	timeout, err := intEnv(180, "EVR_REGISTER_TIMEOUT")
	if err != nil {
		return o, err
	}
	o.RegisterTimeout = time.Duration(timeout) * time.Second
	if env("default", "EVR_LOG") == "all" {
		o.Filter = func(string) bool { return true }
	}
	return o, nil
}

// env returns the first of the named variables that is set, else def.
func env(def string, names ...string) string {
	for _, k := range names {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return def
}

func intEnv(def int, names ...string) (int, error) {
	v := env("", names...)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s=%q is not a number", names[0], v)
	}
	return n, nil
}

func list(names ...string) []string {
	var out []string
	for _, p := range strings.Split(env("", names...), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}
