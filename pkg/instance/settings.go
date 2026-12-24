// Package instance holds the per-server settings both products (Docker and
// Pterodactyl) translate into evr-supervisor's environment.
package instance

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Frames a second a server runs: Echo-RS takes 10 to 240.
const (
	DefaultTickRate = 120
	MaxTickRate     = 240
)

// Settings configure one game server. Zero values mean "use the default".
type Settings struct {
	Regions         []string `yaml:"regions,omitempty,flow" json:"regions,omitempty"`
	Guilds          []string `yaml:"guilds,omitempty,flow" json:"guilds,omitempty"`
	TickRate        int      `yaml:"tick_rate,omitempty" json:"tick_rate,omitempty"`
	AllocateOnly    bool     `yaml:"allocate_only,omitempty" json:"allocate_only,omitempty"` // out of public matchmaking
	Runtime         string   `yaml:"runtime,omitempty" json:"runtime,omitempty"`             // Echo-RS tag or "current"
	ServerDBURI     string   `yaml:"serverdb_uri,omitempty" json:"serverdb_uri,omitempty"`
	HTTPURI         string   `yaml:"http_uri,omitempty" json:"http_uri,omitempty"`
	RegisterTimeout int      `yaml:"register_timeout,omitempty" json:"register_timeout,omitempty"`
	LogAll          bool     `yaml:"log_all,omitempty" json:"log_all,omitempty"`
}

// Merge returns s with every non-zero field of over applied.
func (s Settings) Merge(over Settings) Settings {
	if over.Regions != nil {
		s.Regions = over.Regions
	}
	if over.Guilds != nil {
		s.Guilds = over.Guilds
	}
	setInt(&s.TickRate, over.TickRate)
	setInt(&s.RegisterTimeout, over.RegisterTimeout)
	setStr(&s.Runtime, over.Runtime)
	setStr(&s.ServerDBURI, over.ServerDBURI)
	setStr(&s.HTTPURI, over.HTTPURI)
	s.AllocateOnly = s.AllocateOnly || over.AllocateOnly
	s.LogAll = s.LogAll || over.LogAll
	return s
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)
var tagRe = regexp.MustCompile(`^(current|v\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?)$`)

// ValidName reports whether name can be used as an instance name (it becomes
// part of a container name and a directory).
func ValidName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("instance name %q: use 1-31 lowercase letters, digits and dashes", name)
	}
	return nil
}

// Validate checks the values the supervisor would reject.
func (s Settings) Validate() error {
	if s.TickRate != 0 && (s.TickRate < 10 || s.TickRate > MaxTickRate) {
		return fmt.Errorf("tick rate must be 10-%d, got %d", MaxTickRate, s.TickRate)
	}
	if s.Runtime != "" && !tagRe.MatchString(s.Runtime) {
		return fmt.Errorf("version must be \"current\" or an Echo-RS release like v0.8.4, got %q", s.Runtime)
	}
	for _, l := range [][]string{s.Regions, s.Guilds} {
		for _, v := range l {
			if v == "" || strings.ContainsAny(v, ", ") {
				return fmt.Errorf("invalid list entry %q", v)
			}
		}
	}
	return nil
}

// Env returns the evr-supervisor environment for these settings (secrets and
// the port are added by the caller).
func (s Settings) Env() []string {
	var env []string
	add := func(k, v string) {
		if v != "" {
			env = append(env, k+"="+v)
		}
	}
	add("EVR_REGIONS", strings.Join(s.Regions, ","))
	add("EVR_GUILDS", strings.Join(s.Guilds, ","))
	if s.TickRate != 0 {
		add("EVR_TICK_RATE", strconv.Itoa(s.TickRate))
	}
	add("EVR_VERSION", s.Runtime)
	add("EVR_SERVERDB_URI", s.ServerDBURI)
	add("EVR_HTTP_URI", s.HTTPURI)
	if s.RegisterTimeout != 0 {
		add("EVR_REGISTER_TIMEOUT", strconv.Itoa(s.RegisterTimeout))
	}
	if s.AllocateOnly {
		add("EVR_ALLOCATE_ONLY", "1")
	}
	if s.LogAll {
		add("EVR_LOG", "all")
	}
	return env
}

func setInt(dst *int, v int) {
	if v != 0 {
		*dst = v
	}
}

func setStr(dst *string, v string) {
	if v != "" {
		*dst = v
	}
}
