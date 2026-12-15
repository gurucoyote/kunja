package cmd

import "github.com/spf13/cobra"

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List tasks (open by default; --all includes closed tasks)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return runList(cmd, args)
	},
}

func init() {
	addListFlags(listCmd)
	rootCmd.AddCommand(listCmd)
}
