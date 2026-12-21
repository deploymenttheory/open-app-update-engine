// Command registryctl runs registry operations in a pipeline or locally.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"time"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
)

// version is set by GoReleaser for packaged builds.
var version string

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	return runAt(args, stdout, stderr, time.Now())
}

func runAt(args []string, stdout, stderr io.Writer, now time.Time) error {
	root := &cobra.Command{
		Use:           "registryctl",
		Short:         "Run Open App Update Registry operations",
		Version:       currentVersion(),
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cmd.Help(); err != nil {
				return fmt.Errorf("show help: %w", err)
			}
			return nil
		},
	}
	config.AddFlags(root.PersistentFlags())
	root.AddCommand(
		configCommand(),
		validateCommand(),
		sourcesCommand(),
		discoverCommand(),
		compareCommand(),
		appendCommand(),
		buildCommand(),
		verifyCommand(now),
		runCommand(),
		dispatchCommand(),
		qualifyCommand(),
	)
	root.AddCommand(artifactCommand("collect", nil), artifactCommand("inspect", nil))
	root.SetVersionTemplate("{{.Version}}\n")
	root.SetArgs(append([]string{}, args...))
	root.SetOut(stdout)
	root.SetErr(stderr)
	return execute(root)
}

func execute(root *cobra.Command) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := root.ExecuteContext(ctx); err != nil {
		return fmt.Errorf("registryctl: %w", err)
	}
	return nil
}

// currentVersion returns the release version, or the module version that
// "go install" recorded when this is not a release build.
func currentVersion() string {
	if version != "" {
		return version
	}

	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}

	return "unknown"
}
