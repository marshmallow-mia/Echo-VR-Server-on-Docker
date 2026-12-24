package supervisor

import (
	"regexp"
	"strconv"
	"strings"
)

// Echo-RS's log lines look like
//
//	2026-12-24T13:00:00.123456Z  INFO game server instance started instance=0 port=6792 total=1
//
// The supervisor runs it with debug lines for the game server engine: that is
// where it says that EchoVRCE took the registration.
var (
	ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	lineRe = regexp.MustCompile(`^\d{4}-\d\d-\d\dT[0-9:.]+Z\s+(TRACE|DEBUG|INFO|WARN|ERROR)\s+(.*)$`)
	ipRe   = regexp.MustCompile(`external_ip="?([0-9a-fA-F.:]+)`)
	idRe   = regexp.MustCompile(`server_id=(\d+)`)
	hubRe  = regexp.MustCompile(`^game server registered server=(\d+) endpoint=[^:\s]+:([0-9.]+):(\d+)`)
	// Echo-RS's reason, unquoted, or in quotes when it has spaces.
	reasonRe = regexp.MustCompile(`\breason="?([^"]+)"?`)
	portRe   = regexp.MustCompile(`\bport=(\d+)`)
)

// Clean strips colours from a console line.
func Clean(line string) string { return strings.TrimRight(ansiRe.ReplaceAllString(line, ""), "\r\n ") }

type kind int

const (
	kindNone        kind = iota
	kindRegistered       // the matchmaker took the registration
	kindUnreachable      // the matchmaker can't be reached; Echo-RS keeps trying
	kindRefused          // EchoVRCE refused the registration; Echo-RS gives up
	kindSignedOut        // EchoVRCE refused the server's own sign-in: a new code is needed
	kindNoGuild          // no guild lets this account host
)

type event struct {
	kind  kind
	ip    string
	id    string
	port  int
	level string // of any line that is one of Echo-RS's
	text  string
}

func parse(raw string) event {
	line := Clean(raw)
	m := lineRe.FindStringSubmatch(line)
	if m == nil {
		return event{text: line}
	}
	e := event{level: m[1], text: m[2]}
	first := func(re *regexp.Regexp) string {
		if g := re.FindStringSubmatch(e.text); g != nil {
			return g[1]
		}
		return ""
	}
	switch {
	case e.level == "DEBUG" && strings.HasPrefix(e.text, "registered instance="):
		e.kind, e.ip, e.id = kindRegistered, first(ipRe), first(idRe)
		e.port, _ = strconv.Atoi(first(portRe))
	case strings.HasPrefix(e.text, "game server registered "): // the built-in backend
		if g := hubRe.FindStringSubmatch(e.text); g != nil {
			e.kind, e.id, e.ip = kindRegistered, g[1], g[2]
			e.port, _ = strconv.Atoi(g[3])
		}
	case strings.HasPrefix(e.text, "backend not reachable"):
		e.kind = kindUnreachable
	case (e.level == "ERROR" || e.level == "") && (strings.Contains(e.text, "EchoVRCE refused the sign-in") || strings.Contains(e.text, "the account file has no sign-in")):
		e.kind = kindSignedOut
	case e.level == "ERROR" && strings.HasPrefix(e.text, "the backend refused "):
		e.kind = kindRefused
		if g := reasonRe.FindStringSubmatch(e.text); g != nil {
			e.text = g[1]
		}
	case strings.Contains(e.text, "will list these game servers in no guild"):
		e.kind = kindNoGuild
	}
	return e
}

// DefaultFilter hides Echo-RS's debug lines, which only the supervisor needs.
func DefaultFilter(line string) bool {
	l := parse(line).level
	return l != "DEBUG" && l != "TRACE"
}
