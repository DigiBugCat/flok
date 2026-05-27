package cmd

import (
	"fmt"
	"os"

	"github.com/DigiBugCat/flok/internal/config"
	"github.com/DigiBugCat/flok/internal/hub"
	"github.com/DigiBugCat/flok/internal/mutagen"
	"github.com/DigiBugCat/flok/internal/paths"
	"github.com/spf13/cobra"
)

var getCmd = &cobra.Command{
	Use:   "get <name>",
	Short: "Pull a bundle onto this machine",
	Long: `get fetches the list of paths in a bundle from the hub and starts a
Mutagen sync session for each on this machine.

For each path: if it does not exist locally it is created. If it exists and is
non-empty, get refuses (use --force to override). The initial sync flows from
the hub to this machine.`,
	Args: cobra.ExactArgs(1),
	RunE: func(c *cobra.Command, args []string) error {
		name := args[0]
		if err := hub.ValidateBundleName(name); err != nil {
			return err
		}
		force, _ := c.Flags().GetBool("force")

		cfg, err := config.RequireHub()
		if err != nil {
			return err
		}
		h := hub.New(cfg.Hub)

		exists, err := h.BundleExists(name)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("bundle %q does not exist on hub", name)
		}

		entries, err := h.ListPaths(name)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			fmt.Printf("bundle %q has no paths yet (empty bundle).\n", name)
			return nil
		}

		for _, e := range entries {
			local, err := paths.Expand(e.TildePath)
			if err != nil {
				return err
			}
			empty, err := paths.IsEmptyDir(local)
			if err != nil {
				return err
			}
			if !empty && !force {
				return fmt.Errorf("local path %s exists and is non-empty; refuse to overlay (re-run with --force to override)", local)
			}
			if err := os.MkdirAll(local, 0o755); err != nil {
				return err
			}
			sessionName := paths.SessionName(name, e.TildePath)
			already, err := mutagen.Exists(sessionName)
			if err != nil {
				return err
			}
			if already {
				fmt.Printf("  %s already synced (%s)\n", e.TildePath, sessionName)
				continue
			}
			hubEndpoint := fmt.Sprintf("%s:%s", cfg.Hub, hub.HubBundleDataPath(name, e.ID))
			if err := mutagen.Create(sessionName, local, hubEndpoint, nil); err != nil {
				return fmt.Errorf("syncing %s: %w", e.TildePath, err)
			}
			fmt.Printf("  + %s  (%s)\n", e.TildePath, sessionName)
		}
		fmt.Printf("got bundle %s (%d path%s)\n", name, len(entries), plural(len(entries)))
		return nil
	},
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func init() {
	getCmd.Flags().Bool("force", false, "allow syncing onto non-empty local paths (hub wins on conflict)")
	rootCmd.AddCommand(getCmd)
}
