package cmd

import (
	"fmt"

	"github.com/DigiBugCat/flok/internal/actions"
	"github.com/DigiBugCat/flok/internal/config"
	"github.com/DigiBugCat/flok/internal/hub"
	"github.com/spf13/cobra"
)

var dropCmd = &cobra.Command{
	Use:   "drop <name>",
	Short: "Stop syncing a bundle on this machine (paths stay on disk)",
	Long: `drop terminates this machine's Mutagen sessions for every path in the
bundle. The local files are NOT deleted, and the hub copy plus other machines
are untouched.`,
	Args: cobra.ExactArgs(1),
	RunE: func(c *cobra.Command, args []string) error {
		name := args[0]
		if err := hub.ValidateBundleName(name); err != nil {
			return err
		}
		cfg, err := config.RequireHub()
		if err != nil {
			return err
		}
		stopped, warnings, err := actions.DropBundle(cfg.Hub, name)
		if err != nil {
			return err
		}
		for _, w := range warnings {
			fmt.Printf("warning: %s\n", w)
		}
		fmt.Printf("dropped %s on this machine (%d session%s stopped)\n", name, stopped, plural(stopped))
		return nil
	},
}

func init() { rootCmd.AddCommand(dropCmd) }
