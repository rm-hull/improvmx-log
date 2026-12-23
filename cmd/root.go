package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

func NewRootCmd(version, commit string) *cobra.Command {
	root := &cobra.Command{
		Use:          "improvmx-log",
		Short:        "Copy ImprovMX email logs into SQLite",
		SilenceUsage: true,
		Args:         cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unknown command %q", args[0])
			}
			return cmd.Help()
		},
	}
	root.AddCommand(newVersionCommand(version, commit))
	root.AddCommand(newSyncCommand())
	root.AddCommand(newRunCommand(version))
	root.AddCommand(newHealthcheckCommand())
	return root
}
