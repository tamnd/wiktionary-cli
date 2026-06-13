package cli

import (
	"github.com/spf13/cobra"
)

func (a *App) searchCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search the Wiktionary dictionary",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n := limit
			if n <= 0 {
				n = 10
			}
			a.progressf("searching for %q...", args[0])
			results, err := a.client.Search(cmd.Context(), args[0], n)
			if err != nil {
				return codeError(exitError, err)
			}
			return a.renderOrEmpty(results, len(results))
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 10, "number of results to return")
	return cmd
}
