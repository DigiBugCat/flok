package cmd

import (
	"fmt"

	"github.com/DigiBugCat/flok/internal/config"
	"github.com/DigiBugCat/flok/internal/hub"
	"github.com/DigiBugCat/flok/internal/mutagen"
	"github.com/DigiBugCat/flok/internal/paths"
	"github.com/spf13/cobra"
)

var rmCmd = &cobra.Command{
	Use:   "rm <name> <path>",
	Short: "Remove a path from a bundle (stops sync everywhere)",
	Long: `rm removes <path> from the bundle on the hub and terminates the local
mutagen sync session for it. Other machines will see their local sync sessions
fail on next contact and should be cleaned up with 'flok drop' or 'flok status'.

The local files on this machine are NOT deleted; only the sync is stopped.`,
	Args: cobra.ExactArgs(2),
	RunE: func(c *cobra.Command, args []string) error {
		name, rawPath := args[0], args[1]
		if err := hub.ValidateBundleName(name); err != nil {
			return err
		}
		tildePath := normalizeToTilde(rawPath)

		cfg, err := config.RequireHub()
		if err != nil {
			return err
		}
		h := hub.New(cfg.Hub)

		sessionName := paths.SessionName(name, tildePath)
		if err := mutagen.Terminate(sessionName); err != nil {
			fmt.Printf("warning: terminating local session: %v\n", err)
		}
		if err := h.RemovePath(name, tildePath); err != nil {
			return err
		}
		fmt.Printf("removed %s from %s\n", tildePath, name)
		return nil
	},
}

// normalizeToTilde turns an absolute or relative-to-cwd path into tilde-form
// when it sits under $HOME. Used by commands that operate on existing entries
// where we can't necessarily stat the path (it may have been deleted already).
func normalizeToTilde(p string) string {
	exp, err := paths.Expand(p)
	if err != nil {
		return p
	}
	return paths.Contract(exp)
}

func init() { rootCmd.AddCommand(rmCmd) }
