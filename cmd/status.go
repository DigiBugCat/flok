package cmd

import (
	"fmt"

	"github.com/DigiBugCat/flok/internal/mutagen"
	"github.com/spf13/cobra"
)

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show this machine's flok-managed Mutagen sessions",
	Args:  cobra.NoArgs,
	RunE: func(c *cobra.Command, args []string) error {
		sessions, err := mutagen.List()
		if err != nil {
			return err
		}
		if len(sessions) == 0 {
			fmt.Println("(no flok sessions)")
			return nil
		}
		for _, s := range sessions {
			fmt.Printf("%s\n  alpha:  %s\n  beta:   %s\n  status: %s\n", s.Name, s.Alpha.Display(), s.Beta.Display(), s.Status)
		}
		return nil
	},
}

func init() { rootCmd.AddCommand(statusCmd) }
