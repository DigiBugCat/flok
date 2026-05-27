package cmd

import (
	"fmt"

	"github.com/DigiBugCat/flok/internal/config"
	"github.com/DigiBugCat/flok/internal/hub"
	"github.com/DigiBugCat/flok/internal/mutagen"
	"github.com/DigiBugCat/flok/internal/paths"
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
		h := hub.New(cfg.Hub)
		entries, err := h.ListPaths(name)
		if err != nil {
			return err
		}
		stopped := 0
		for _, e := range entries {
			sessionName := paths.SessionName(name, e.TildePath)
			if err := mutagen.Terminate(sessionName); err != nil {
				fmt.Printf("warning: %s: %v\n", sessionName, err)
				continue
			}
			stopped++
		}
		fmt.Printf("dropped %s on this machine (%d session%s stopped)\n", name, stopped, plural(stopped))
		return nil
	},
}

func init() { rootCmd.AddCommand(dropCmd) }
