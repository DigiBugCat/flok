package cmd

import (
	"fmt"

	"github.com/DigiBugCat/flok/internal/config"
	"github.com/DigiBugCat/flok/internal/hub"
	"github.com/spf13/cobra"
)

var hubCmd = &cobra.Command{
	Use:   "hub",
	Short: "Configure or inspect the canonical sync host",
}

var hubSetCmd = &cobra.Command{
	Use:   "set <user@host>",
	Short: "Set the hub address and verify SSH connectivity",
	Args:  cobra.ExactArgs(1),
	RunE: func(c *cobra.Command, args []string) error {
		addr := args[0]
		h := hub.New(addr)
		if err := h.Ping(); err != nil {
			return fmt.Errorf("hub unreachable: %w", err)
		}
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		cfg.Hub = addr
		if err := config.Save(cfg); err != nil {
			return err
		}
		fmt.Printf("hub set: %s\n", addr)
		return nil
	},
}

var hubShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Print the configured hub address",
	Args:  cobra.NoArgs,
	RunE: func(c *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if cfg.Hub == "" {
			fmt.Println("(no hub configured)")
			return nil
		}
		fmt.Println(cfg.Hub)
		return nil
	},
}

func init() {
	hubCmd.AddCommand(hubSetCmd, hubShowCmd)
	rootCmd.AddCommand(hubCmd)
}
