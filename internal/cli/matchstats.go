package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/marshmallow-mia/Echo-VR-Server-on-Docker/v3/pkg/match"
)

func matchCmd(g *globals) *cobra.Command {
	var history int
	c := &cobra.Command{
		Use: "match NAME", Short: "Show a server's current or last match (match stats)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := g.app()
			if err != nil {
				return err
			}
			m, ok := a.Match(args[0])
			hist, err := a.MatchHistory(args[0])
			if err != nil {
				return err
			}
			if history >= 0 && len(hist) > history {
				hist = hist[:history]
			}
			out := struct {
				Match   *match.Match    `json:"match"`
				History []match.Summary `json:"history"`
			}{History: hist}
			if ok {
				out.Match = &m
			}
			return g.print(out, func(w io.Writer) {
				if !ok {
					fmt.Fprintln(w, "No match yet.")
				} else {
					match.Fprint(w, m)
				}
				match.FprintHistory(w, hist)
			})
		},
	}
	c.Flags().IntVar(&history, "history", 10, "finished matches to list (-1 for all)")
	return c
}
