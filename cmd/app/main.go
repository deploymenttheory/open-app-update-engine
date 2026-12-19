// Command app is a placeholder command-line program.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// version is set by GoReleaser when it builds a release.
var version string

func main() {
	err := run(os.Args[1:], os.Stdout, os.Stderr)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("app", flag.ContinueOnError)
	flags.SetOutput(stderr)
	showVersion := flags.Bool("version", false, "print the version and exit")

	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parse arguments: %w", err)
	}

	if *showVersion {
		if _, err := fmt.Fprintln(stdout, currentVersion()); err != nil {
			return fmt.Errorf("print version: %w", err)
		}

		return nil
	}

	flags.Usage()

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
