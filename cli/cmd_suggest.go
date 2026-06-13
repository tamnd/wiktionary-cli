package cli

import (
	"github.com/spf13/cobra"
)

func (a *App) suggestCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "suggest <prefix>",
		Short: "Autocomplete word suggestions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n := limit
			if n <= 0 {
				n = 10
			}
			a.progressf("suggesting for %q...", args[0])
			suggestions, err := a.client.Suggest(cmd.Context(), args[0], n)
			if err != nil {
				return codeError(exitError, err)
			}
			return a.renderOrEmpty(suggestions, len(suggestions))
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 10, "number of suggestions to return")
	return cmd
}
