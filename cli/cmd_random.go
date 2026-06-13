package cli

import (
	"github.com/spf13/cobra"
)

func (a *App) randomCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "random",
		Short: "Show random Wiktionary pages",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			n := limit
			if n <= 0 {
				n = 5
			}
			a.progressf("fetching %d random pages...", n)
			pages, err := a.client.Random(cmd.Context(), n)
			if err != nil {
				return codeError(exitError, err)
			}
			return a.renderOrEmpty(pages, len(pages))
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 5, "number of random pages to return")
	return cmd
}
