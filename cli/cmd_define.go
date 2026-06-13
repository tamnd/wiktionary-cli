package cli

import (
	"errors"

	"github.com/spf13/cobra"
	"github.com/tamnd/wiktionary-cli/wiktionary"
)

func (a *App) defineCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "define <word>",
		Short: "Show definitions for a word",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			word := args[0]
			a.progressf("defining %q...", word)
			defs, err := a.client.Define(cmd.Context(), word)
			if err != nil {
				if errors.Is(err, wiktionary.ErrNotFound) {
					return codeError(exitNoData, err)
				}
				return codeError(exitError, err)
			}
			return a.renderOrEmpty(defs, len(defs))
		},
	}
}
