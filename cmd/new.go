package cmd

import (
	"fmt"

	"github.com/DigiBugCat/flok/internal/actions"
	"github.com/DigiBugCat/flok/internal/config"
	"github.com/DigiBugCat/flok/internal/hub"
	"github.com/spf13/cobra"
)

var newCmd = &cobra.Command{
	Use:   "new <name>",
	Short: "Create a new empty bundle on the hub",
	Args:  cobra.ExactArgs(1),
	RunE: func(c *cobra.Command, args []string) error {
		name := args[0]
		if err := hub.ValidateBundleName(name); err != nil {
			return err
		}
		cfg, err := config.RequireHub()
		if err != nil {
			return err
		}
		if err := actions.NewBundle(cfg.Hub, name); err != nil {
			return err
		}
		fmt.Printf("created bundle: %s\n", name)
		fmt.Printf("next: flok add %s <path>\n", name)
		return nil
	},
}

func init() { rootCmd.AddCommand(newCmd) }
