package cmd

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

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
	Long: `set verifies SSH connectivity to <user@host> and saves it as the hub.

If the SSH ping fails because of an auth error and you are running interactively,
flok offers to set up key-based auth using your existing key (or to generate one)
and runs ssh-copy-id on your behalf.`,
	Args: cobra.ExactArgs(1),
	RunE: func(c *cobra.Command, args []string) error {
		addr := args[0]
		h := hub.New(addr)

		if err := h.Ping(); err != nil {
			if looksLikeAuthError(err) && isInteractive() {
				fmt.Printf("hub unreachable: %v\n\n", err)
				if setupErr := interactiveKeySetup(addr); setupErr != nil {
					return fmt.Errorf("key setup: %w", setupErr)
				}
				if err := h.Ping(); err != nil {
					return fmt.Errorf("still unreachable after key setup: %w", err)
				}
			} else {
				return fmt.Errorf("hub unreachable: %w", err)
			}
		}

		cfg, err := config.Load()
		if err != nil {
			return err
		}
		cfg.Hub = addr
		cfg.HubName, _ = h.Hostname() // best-effort; not fatal if it fails
		if err := config.Save(cfg); err != nil {
			return err
		}
		fmt.Printf("hub registered: %s\n", hub.DisplayName(cfg.Hub, cfg.HubName))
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
		fmt.Println(hub.DisplayName(cfg.Hub, cfg.HubName))
		return nil
	},
}

// looksLikeAuthError reports whether an SSH failure was likely due to missing
// or wrong credentials, as opposed to a network/host problem. Used to decide
// whether offering key setup makes sense.
func looksLikeAuthError(err error) bool {
	msg := err.Error()
	for _, marker := range []string{
		"Permission denied",
		"publickey",
		"password",
		"authentication failed",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// isInteractive reports whether stdin is connected to a terminal. Key setup is
// useless without one (we can't read the user's menu choice or pass through the
// ssh-copy-id password prompt).
func isInteractive() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

// interactiveKeySetup walks the user through picking or generating an SSH key
// and copying it to the remote with ssh-copy-id.
func interactiveKeySetup(addr string) error {
	if _, err := exec.LookPath("ssh-copy-id"); err != nil {
		return fmt.Errorf("ssh-copy-id not on PATH; install it or set up keys manually")
	}

	candidates, err := findPublicKeys()
	if err != nil {
		return err
	}

	fmt.Println("Set up SSH key auth?")
	for i, k := range candidates {
		fmt.Printf("  [%d] Use existing key: %s\n", i+1, k)
	}
	genIdx := len(candidates) + 1
	cancelIdx := genIdx + 1
	fmt.Printf("  [%d] Generate a new ed25519 key\n", genIdx)
	fmt.Printf("  [%d] Cancel\n", cancelIdx)

	choice, err := readChoice(cancelIdx)
	if err != nil {
		return err
	}
	if choice == cancelIdx {
		return fmt.Errorf("cancelled by user")
	}

	var pubKey string
	if choice == genIdx {
		pubKey, err = generateEd25519Key()
		if err != nil {
			return err
		}
	} else {
		pubKey = candidates[choice-1]
	}

	fmt.Printf("\nCopying %s to %s\n", pubKey, addr)
	fmt.Println("(you'll be prompted for the remote password once)")
	cmd := exec.Command("ssh-copy-id", "-i", pubKey, addr)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ssh-copy-id failed: %w", err)
	}
	return nil
}

// findPublicKeys returns the standard SSH public key paths that exist for the
// current user, in the order ssh prefers them (ed25519 first).
func findPublicKeys() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	var found []string
	for _, name := range []string{"id_ed25519.pub", "id_ecdsa.pub", "id_rsa.pub"} {
		p := filepath.Join(home, ".ssh", name)
		if _, err := os.Stat(p); err == nil {
			found = append(found, p)
		}
	}
	return found, nil
}

// generateEd25519Key creates ~/.ssh/id_ed25519 if it does not already exist
// and returns the path to its public key.
func generateEd25519Key() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	priv := filepath.Join(home, ".ssh", "id_ed25519")
	pub := priv + ".pub"
	if _, err := os.Stat(priv); err == nil {
		return "", fmt.Errorf("%s already exists; pick it from the menu instead of generating", priv)
	}
	if err := os.MkdirAll(filepath.Dir(priv), 0o700); err != nil {
		return "", err
	}
	user := os.Getenv("USER")
	cmd := exec.Command("ssh-keygen",
		"-t", "ed25519",
		"-f", priv,
		"-N", "",
		"-C", fmt.Sprintf("%s@flok", user),
	)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return pub, nil
}

func readChoice(max int) (int, error) {
	fmt.Print("> ")
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > max {
		return 0, fmt.Errorf("invalid choice %q (expected 1-%d)", strings.TrimSpace(line), max)
	}
	return n, nil
}

func init() {
	hubCmd.AddCommand(hubSetCmd, hubShowCmd)
	rootCmd.AddCommand(hubCmd)
}
