package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/DigiBugCat/flok/internal/config"
	"github.com/DigiBugCat/flok/internal/hub"
	"github.com/DigiBugCat/flok/internal/mutagen"
	"github.com/DigiBugCat/flok/internal/paths"
	"github.com/spf13/cobra"
)

var addCmd = &cobra.Command{
	Use:   "add <name> <path>",
	Short: "Add a local path to a bundle and start syncing it",
	Long: `add registers <path> with the named bundle on the hub and starts a
Mutagen sync session between this machine and the hub.

<path> must exist locally; it will be the seed for the bundle on the hub.
Use tilde-form (~/foo) or absolute paths; the path is stored in tilde-form
so it can be replayed on machines with a different home directory.`,
	Args: cobra.ExactArgs(2),
	RunE: func(c *cobra.Command, args []string) error {
		name, rawPath := args[0], args[1]
		if err := hub.ValidateBundleName(name); err != nil {
			return err
		}

		expanded, err := paths.Expand(rawPath)
		if err != nil {
			return err
		}
		expanded, err = filepath.Abs(expanded)
		if err != nil {
			return err
		}
		info, err := os.Stat(expanded)
		if err != nil {
			return fmt.Errorf("local path: %w", err)
		}
		if !info.IsDir() {
			return fmt.Errorf("only directory paths are supported (got %s)", expanded)
		}
		tildePath := paths.Contract(expanded)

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
			return fmt.Errorf("bundle %q does not exist on hub. run: flok new %s", name, name)
		}

		entry, err := h.AddPath(name, tildePath)
		if err != nil {
			return err
		}

		sessionName := paths.SessionName(name, tildePath)
		hubEndpoint := fmt.Sprintf("%s:%s", cfg.Hub, hub.HubBundleDataPath(name, entry.ID))
		if err := mutagen.Create(sessionName, expanded, hubEndpoint, nil); err != nil {
			// Best-effort rollback so the hub doesn't accumulate orphaned records.
			_ = h.RemovePath(name, tildePath)
			return fmt.Errorf("starting mutagen session: %w", err)
		}

		fmt.Printf("added %s to %s\n", tildePath, name)
		fmt.Printf("  session: %s\n", sessionName)
		fmt.Printf("  hub:     %s\n", hubEndpoint)
		return nil
	},
}

func init() { rootCmd.AddCommand(addCmd) }
