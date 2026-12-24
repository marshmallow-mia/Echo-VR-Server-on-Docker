// Package match follows the match a server hosts, from the status file Echo-RS
// writes every 2 seconds, and keeps it in the instance's home directory for
// host tools and the Pelican panel plugin: match.json (the current or last
// match) and match-history.json (finished matches, newest first).
package match

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Version is match.json's and match-history.json's format version. 2 came with
// Echo-RS: player stats, positions and the play-by-play are gone.
const Version = 2

// HistoryMax is how many finished matches match-history.json keeps.
const HistoryMax = 50

// EventsMax is how many events match.json keeps.
const EventsMax = 30

// File names inside an instance's home directory.
const (
	FileName    = "match.json"
	HistoryFile = "match-history.json"
)

// Match is match.json: the match a server hosts now (Active) or hosted last.
type Match struct {
	Version      int       `json:"version"`
	UpdatedAt    time.Time `json:"updated_at"`
	Active       bool      `json:"active"`
	SessionID    string    `json:"session_id,omitempty"`
	StartedAt    time.Time `json:"started_at,omitzero"`
	EndedAt      time.Time `json:"ended_at,omitzero"`
	GameType     string    `json:"game_type,omitempty"` // echo_arena, echo_combat, …
	Map          string    `json:"map,omitempty"`       // mpl_arena_a, mpl_combat_dyson, …
	Status       string    `json:"status,omitempty"`    // where the match is, for people: Playing, Round over, …
	Clock        float64   `json:"clock"`               // seconds left
	ClockDisplay string    `json:"clock_display,omitempty"`
	Round        int       `json:"round,omitempty"` // combat capture maps
	// Blue and Orange are the teams; a social lobby has none. Points are the
	// arena's score, or the rounds won on a combat capture map.
	Blue       *Team    `json:"blue,omitempty"`
	Orange     *Team    `json:"orange,omitempty"`
	Scored     bool     `json:"scored,omitempty"` // Points mean something (not on payload maps)
	Spectators []Player `json:"spectators,omitempty"`
	Lobby      []Player `json:"lobby,omitempty"`  // the players of a social lobby
	Players    int      `json:"players"`          // without spectators
	Events     []Event  `json:"events,omitempty"` // newest first
}

// Team is one side.
type Team struct {
	Points  float64  `json:"points"`
	Players []Player `json:"players"`
}

// Player is one player. UserID is the platform id ("OVR_ORG-123").
type Player struct {
	Name   string `json:"name"`
	UserID string `json:"user_id,omitempty"`
	Slot   int    `json:"slot"`
	Ping   int    `json:"ping"`
}

// Event types.
const (
	EventGoal   = "goal"
	EventRound  = "round"
	EventStatus = "status"
	EventJoin   = "join"
	EventLeave  = "leave"
	EventSwitch = "switch"
)

// Event is something that happened in the match.
type Event struct {
	At     time.Time `json:"at"`
	Clock  string    `json:"clock,omitempty"`
	Type   string    `json:"type"`
	Team   string    `json:"team,omitempty"`
	Player string    `json:"player,omitempty"`
	Text   string    `json:"text"`
}

// Summary is one finished match in match-history.json.
type Summary struct {
	SessionID string          `json:"session_id"`
	GameType  string          `json:"game_type,omitempty"`
	Map       string          `json:"map,omitempty"`
	StartedAt time.Time       `json:"started_at"`
	EndedAt   time.Time       `json:"ended_at"`
	Duration  int             `json:"duration_s"`
	Scored    bool            `json:"scored,omitempty"`
	Blue      float64         `json:"blue_points"`
	Orange    float64         `json:"orange_points"`
	Winner    string          `json:"winner,omitempty"` // blue, orange, tie
	Players   []SummaryPlayer `json:"players,omitempty"`
}

// SummaryPlayer is a player as last seen in a match.
type SummaryPlayer struct {
	Name   string `json:"name"`
	UserID string `json:"user_id,omitempty"`
	Team   string `json:"team"` // blue, orange, spectator
}

// History is match-history.json.
type History struct {
	Version int       `json:"version"`
	Matches []Summary `json:"matches"` // newest first
}

// ServerStatus is Echo-RS's status file (--status-file).
type ServerStatus struct {
	Updated int64    `json:"updated"` // Unix seconds
	Version string   `json:"version"`
	Servers []Server `json:"servers"`
}

// Server is one game server in the status file.
type Server struct {
	Instance int      `json:"instance"`
	Port     int      `json:"port"`
	Session  *Session `json:"session"` // nil while it waits for a match
}

// Session is the match or lobby a game server hosts.
type Session struct {
	Lobby string `json:"lobby"`
	Mode  string `json:"mode"`
	Map   string `json:"map"`
	Score *struct {
		Blue   *float64 `json:"blue"`
		Orange *float64 `json:"orange"`
		Rounds *[2]int  `json:"rounds"` // combat capture maps: blue, orange
		Round  *int     `json:"round"`
		Clock  float64  `json:"clock_s"`
		Phase  string   `json:"phase"`
	} `json:"score"`
	Players []struct {
		Slot int     `json:"slot"`
		Name string  `json:"name"`
		Team string  `json:"team"`
		Ping *int    `json:"ping_ms"`
		ID   *string `json:"id"`
	} `json:"players"`
}

// ReadServerStatus loads Echo-RS's status file.
func ReadServerStatus(path string) (ServerStatus, error) {
	var s ServerStatus
	err := readJSON(path, &s)
	return s, err
}

// GameType is the session's game type by the game's own name.
func (s *Session) GameType() string { return nameOf(gameTypes, s.Mode) }

// Level is the session's map by the game's own name.
func (s *Session) Level() string { return nameOf(levels, s.Map) }

// phases are Echo-RS's phases as people read them.
var phases = map[string]string{
	"Waiting": "Waiting for players", "Countdown": "Starting", "PreMatch": "Starting", "Launch": "Round starting",
	"TeamRoom": "Team room", "RoundStart": "Round starting", "Playing": "Playing", "Goal": "Goal", "RoundOver": "Round over", "Over": "Match over",
}

type seat struct {
	Player
	side string
}

// Tracker turns the status file's sessions into a Match, with events found by
// comparing each one with the one before.
type Tracker struct {
	m      Match
	seats  map[string]seat
	roster map[string]SummaryPlayer
	order  []string
	phase  string
}

// Active reports whether the tracked match is still running.
func (t *Tracker) Active() bool { return t.m.Active }

// Session is the tracked match's session id.
func (t *Tracker) Session() string { return t.m.SessionID }

// Match returns the current match.
func (t *Tracker) Match() Match {
	m := t.m
	m.Events = append([]Event(nil), t.m.Events...)
	return m
}

// Observe takes the session a server hosts now. Another session than the one
// before starts a new match: Finish the old one first.
func (t *Tracker) Observe(s *Session, now time.Time) {
	now = now.UTC()
	first := !t.m.Active || t.m.SessionID != s.Lobby
	if first {
		*t = Tracker{m: Match{Version: Version, Active: true, SessionID: s.Lobby, StartedAt: now}, seats: map[string]seat{}, roster: map[string]SummaryPlayer{}}
	}
	m := &t.m
	m.GameType, m.Map = s.GameType(), s.Level()
	lobby := IsLobby(m.GameType)
	var blue, orange float64
	if sc := s.Score; sc != nil {
		m.Clock, m.ClockDisplay = sc.Clock, clock(sc.Clock)
		if sc.Round != nil {
			m.Round = *sc.Round
		}
		switch {
		case sc.Rounds != nil:
			m.Scored, blue, orange = true, float64(sc.Rounds[0]), float64(sc.Rounds[1])
		case sc.Blue != nil && sc.Orange != nil:
			m.Scored, blue, orange = true, *sc.Blue, *sc.Orange
		}
		m.Status = nameOf(phases, sc.Phase)
		if !first && sc.Phase != t.phase && (sc.Phase == "RoundOver" || sc.Phase == "Over" || sc.Phase == "RoundStart" || sc.Phase == "Launch" && t.phase != "Goal") {
			t.event(Event{At: now, Type: EventStatus, Text: m.Status})
		}
		t.phase = sc.Phase
	}
	if !first && m.Blue != nil && m.Orange != nil {
		t.scored(now, "blue", blue-m.Blue.Points, s)
		t.scored(now, "orange", orange-m.Orange.Points, s)
	}
	m.Blue, m.Orange, m.Spectators, m.Lobby, m.Players = nil, nil, nil, nil, 0
	if !lobby {
		m.Blue, m.Orange = &Team{Points: blue, Players: []Player{}}, &Team{Points: orange, Players: []Player{}}
	}
	seats := map[string]seat{}
	for _, p := range s.Players {
		pl := Player{Name: p.Name, Slot: p.Slot}
		if p.Ping != nil {
			pl.Ping = *p.Ping
		}
		if p.ID != nil {
			pl.UserID = *p.ID
		}
		key := pl.UserID
		if key == "" {
			key = "name:" + pl.Name
		}
		side := p.Team
		switch {
		case side == "spectator" || side == "moderator":
			side = "spectator"
			m.Spectators = append(m.Spectators, pl)
		case lobby:
			side = "social"
			m.Lobby = append(m.Lobby, pl)
			m.Players++
		case side == "orange":
			m.Orange.Players = append(m.Orange.Players, pl)
			m.Players++
		default:
			side = "blue"
			m.Blue.Players = append(m.Blue.Players, pl)
			m.Players++
		}
		seats[key] = seat{pl, side}
		if _, ok := t.roster[key]; !ok {
			t.order = append(t.order, key)
		}
		old := t.roster[key]
		sp := SummaryPlayer{Name: pl.Name, UserID: pl.UserID, Team: side}
		if side == "spectator" && old.Team != "" {
			sp.Team = old.Team // keep the side they played on
		}
		t.roster[key] = sp
	}
	t.moves(now, seats)
	t.seats = seats
}

func (t *Tracker) scored(now time.Time, side string, by float64, s *Session) {
	if by <= 0 {
		return
	}
	if s.Score != nil && s.Score.Rounds != nil {
		t.event(Event{At: now, Type: EventRound, Team: side, Text: title(side) + " won the round"})
		return
	}
	t.event(Event{At: now, Type: EventGoal, Team: side, Text: fmt.Sprintf("%s scored %s", title(side), Points(by))})
}

// moves reports who came, left or changed sides.
func (t *Tracker) moves(now time.Time, seats map[string]seat) {
	keys := map[string]bool{}
	for k := range seats {
		keys[k] = true
	}
	for k := range t.seats {
		keys[k] = true
	}
	var sorted []string
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		was, had := t.seats[k]
		is, has := seats[k]
		where := map[string]string{"blue": " blue", "orange": " orange", "spectator": " as a spectator"}
		switch {
		case has && !had:
			t.event(Event{At: now, Type: EventJoin, Team: is.side, Player: is.Name, Text: is.Name + " joined" + where[is.side]})
		case had && !has:
			t.event(Event{At: now, Type: EventLeave, Team: was.side, Player: was.Name, Text: was.Name + " left"})
		case was.side != is.side:
			t.event(Event{At: now, Type: EventSwitch, Team: is.side, Player: is.Name, Text: is.Name + " switched to " + is.side})
		}
	}
}

func (t *Tracker) event(e Event) {
	e.Clock = t.m.ClockDisplay
	t.m.Events = append([]Event{e}, t.m.Events...)
	if len(t.m.Events) > EventsMax {
		t.m.Events = t.m.Events[:EventsMax]
	}
}

// Finish ends the match and returns its summary; ok is false when none ran.
func (t *Tracker) Finish(now time.Time) (Summary, bool) {
	if !t.m.Active {
		return Summary{}, false
	}
	m := &t.m
	m.Active, m.EndedAt = false, now.UTC()
	sum := Summary{SessionID: m.SessionID, GameType: m.GameType, Map: m.Map, StartedAt: m.StartedAt, EndedAt: m.EndedAt,
		Duration: int(m.EndedAt.Sub(m.StartedAt).Seconds()), Scored: m.Scored}
	if m.Scored && m.Blue != nil && m.Orange != nil {
		sum.Blue, sum.Orange, sum.Winner = m.Blue.Points, m.Orange.Points, "tie"
		if sum.Blue > sum.Orange {
			sum.Winner = "blue"
		} else if sum.Orange > sum.Blue {
			sum.Winner = "orange"
		}
	}
	for _, k := range t.order {
		sum.Players = append(sum.Players, t.roster[k])
	}
	return sum, true
}

func clock(s float64) string {
	n := int(s)
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

func title(side string) string {
	if side == "orange" {
		return "Orange"
	}
	return "Blue"
}

// WriteMatch stores m as home's match.json.
func WriteMatch(home string, m Match) error {
	m.Version, m.UpdatedAt = Version, time.Now().UTC()
	return writeJSON(filepath.Join(home, FileName), m)
}

// ReadMatch loads home's match.json.
func ReadMatch(home string) (Match, error) {
	var m Match
	err := readJSON(filepath.Join(home, FileName), &m)
	return m, err
}

// AppendHistory puts s first in home's match-history.json, keeping HistoryMax.
func AppendHistory(home string, s Summary) error {
	h, _ := ReadHistory(home)
	h.Version = Version
	out := []Summary{s}
	for _, old := range h.Matches {
		if old.SessionID != s.SessionID || s.SessionID == "" {
			out = append(out, old)
		}
	}
	h.Matches = out[:min(len(out), HistoryMax)]
	return writeJSON(filepath.Join(home, HistoryFile), h)
}

// ReadHistory loads home's match-history.json.
func ReadHistory(home string) (History, error) {
	var h History
	err := readJSON(filepath.Join(home, HistoryFile), &h)
	return h, err
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(append(b, '\n'))
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return errors.New(path + ": empty")
	}
	return json.Unmarshal(b, v)
}
