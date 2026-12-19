package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
)

func configCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "config",
		Short: "Show effective job settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, err := config.Resolve(cmd.Flags())
			if err != nil {
				return fmt.Errorf("resolve settings: %w", err)
			}
			if settings.Format == "table" {
				return writeTable(cmd.OutOrStdout(), settings)
			}
			if err := json.NewEncoder(cmd.OutOrStdout()).Encode(settings); err != nil {
				return fmt.Errorf("write settings: %w", err)
			}
			return nil
		},
	}
}

func writeTable(out io.Writer, s config.Settings) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	rows := [][2]string{
		{"config", s.Config},
		{"products", s.Products},
		{"product", strings.Join(s.Product, ",")},
		{"platform", s.Platform},
		{"channel", s.Channel},
		{"source", s.Source},
		{"output", s.Output},
		{"format", s.Format},
	}
	for _, row := range rows {
		if _, err := fmt.Fprintf(w, "%s\t%s\n", row[0], row[1]); err != nil {
			return fmt.Errorf("write table: %w", err)
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("flush table: %w", err)
	}
	return nil
}
