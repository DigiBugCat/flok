package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "flok",
	Short: "Mutagen helper for multi-machine path sync",
	Long: `flok is a thin wrapper around Mutagen that lets you sync named bundles
of arbitrary paths between machines via a single canonical "hub" host.

A bundle is a named set of absolute paths. Each path is synced bidirectionally
between every machine that has the bundle and the hub.`,
	SilenceUsage: true,
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
