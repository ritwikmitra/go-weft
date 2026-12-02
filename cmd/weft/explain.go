package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ritwikmitra/go-weft/catalog"
)

func explainCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "explain [CODE]",
		Short: "Explain a WEFT error code, or list all codes",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				all := catalog.All()
				var b strings.Builder
				for _, e := range all {
					fmt.Fprintf(&b, "%s  %s\n", e.Code, e.Title)
				}
				return g.print(all, strings.TrimRight(b.String(), "\n"))
			}
			e, ok := catalog.Lookup(args[0])
			if !ok {
				return fmt.Errorf("unknown code %q; run `weft explain` to list codes", args[0])
			}
			return g.print(e, fmt.Sprintf("%s: %s\n\nCause: %s\n\nFix:   %s", e.Code, e.Title, e.Cause, e.Fix))
		},
	}
}
