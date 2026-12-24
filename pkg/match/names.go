package match

import (
	"fmt"
	"strconv"
	"strings"
)

// Display names of game types and levels; others are shown as they are.
var (
	GameTypeNames = map[string]string{
		"echo_arena":           "Arena",
		"echo_arena_private":   "Arena (private)",
		"echo_arena_public_ai": "Arena vs AI",
		"echo_arena_practice":  "Arena practice",
		"echo_combat":          "Combat",
		"echo_combat_private":  "Combat (private)",
		"social_2.0":           "Lobby",
		"social_2.0_private":   "Lobby (private)",
		"social_2.0_npe":       "Lobby (tutorial)",
	}
	LevelNames = map[string]string{
		"mpl_arena_a":           "Arena",
		"mpl_lobby_b2":          "Lobby",
		"mpl_combat_dyson":      "Dyson",
		"mpl_combat_combustion": "Combustion",
		"mpl_combat_fission":    "Fission",
		"mpl_combat_gauss":      "Surge",
	}
)

// GameTypeName is a game type's display name.
func GameTypeName(s string) string {
	if n, ok := GameTypeNames[strings.ToLower(s)]; ok {
		return n
	}
	return s
}

// LevelName is a level's display name.
func LevelName(s string) string {
	if n, ok := LevelNames[strings.ToLower(s)]; ok {
		return n
	}
	return s
}

// Line is a one-line description of m for terminals, e.g.
// "Arena · blue 2 – 1 orange · 03:12.00 · 8 players".
func Line(m Match) string {
	var parts []string
	mode := GameTypeName(m.GameType)
	if lv := LevelName(m.Map); lv != "" && !strings.EqualFold(lv, mode) {
		mode = strings.TrimSpace(mode + " on " + lv)
	}
	if mode != "" {
		parts = append(parts, mode)
	}
	if m.Blue != nil && m.Orange != nil && !IsLobby(m.GameType) {
		parts = append(parts, fmt.Sprintf("blue %s – %s orange", Points(m.Blue.Points), Points(m.Orange.Points)))
	}
	switch {
	case m.ClockDisplay != "":
		parts = append(parts, m.ClockDisplay)
	case m.Round > 0:
		parts = append(parts, fmt.Sprintf("round %d", m.Round))
	}
	parts = append(parts, fmt.Sprintf("%d players", m.Players))
	return strings.Join(parts, " · ")
}

// Points formats a score.
func Points(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// IsLobby reports whether a game type is a social lobby rather than a match.
func IsLobby(gameType string) bool { return strings.HasPrefix(strings.ToLower(gameType), "social") }

// gameTypes and levels turn the labels in Echo-RS's status file back into the
// game's own names, which match.json holds.
var (
	gameTypes = map[string]string{
		"Arena (public)":         "echo_arena",
		"Arena (private)":        "echo_arena_private",
		"Arena vs AI":            "echo_arena_public_ai",
		"Arena practice":         "echo_arena_practice",
		"Combat (public)":        "echo_combat",
		"Combat (private)":       "echo_combat_private",
		"Social lobby":           "social_2.0",
		"Social lobby (private)": "social_2.0_private",
	}
	levels = map[string]string{
		"Arena":              "mpl_arena_a",
		"Lobby":              "mpl_lobby_b2",
		"Combat: Dyson":      "mpl_combat_dyson",
		"Combat: Combustion": "mpl_combat_combustion",
		"Combat: Fission":    "mpl_combat_fission",
		"Combat: Gauss":      "mpl_combat_gauss",
	}
)

func nameOf(names map[string]string, label string) string {
	if n, ok := names[label]; ok {
		return n
	}
	return label
}
