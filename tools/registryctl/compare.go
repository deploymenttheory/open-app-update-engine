package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
)

func compareCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "compare",
		Short: "Compare one selected installer with catalogue assertions",
		Args:  cobra.NoArgs,
		RunE:  compare,
	}
	cmd.Flags().String("input", "", "private selection and catalogue assertions")
	cmd.Flags().String("profile", "", "collector profile used during discovery")
	return cmd
}

func compare(cmd *cobra.Command, _ []string) error {
	s, err := config.Resolve(cmd.Flags())
	if err != nil {
		return fmt.Errorf("compare settings: %w", err)
	}
	products, err := readTree(cmd.Context(), s.Products, false)
	if err != nil {
		return err
	}
	report, err := discovery.Compare(
		cmd.Flags().Lookup("input").Value.String(),
		cmd.Flags().Lookup("profile").Value.String(),
		products,
	)
	if err != nil {
		return fmt.Errorf("compare: %w", err)
	}
	if s.Format == "table" {
		return printComparison(cmd.OutOrStdout(), report)
	}
	if err := json.NewEncoder(cmd.OutOrStdout()).Encode(report); err != nil {
		return fmt.Errorf("write comparison: %w", err)
	}
	return nil
}

func printComparison(out io.Writer, report discovery.Comparison) error {
	var b strings.Builder
	write := func(name, status, note string, c discovery.Result) {
		fmt.Fprintf(
			&b,
			"%s\t%s\t%q\t%q\t%q\t%q\t%q\n",
			name,
			status,
			c.Target,
			c.Version,
			c.Source,
			c.Ref,
			note,
		)
	}
	b.WriteString("SOURCE\tSTATUS\tTARGET\tVERSION\tENDPOINT\tREFERENCE\tNOTE\n")
	origin := report.Selected.Role
	if origin == "" {
		origin = "vendor"
	}
	write(origin, "selected", "hold="+strconv.FormatBool(report.Hold), report.Selected)
	for _, a := range report.Assertions {
		if a.Claim == nil {
			write(
				a.Catalogue,
				a.Verdict,
				a.Failure,
				discovery.Result{Target: report.Selected.Target},
			)
			continue
		}
		note := ""
		if a.Shared {
			note = "shared upstream"
		}
		write(a.Catalogue, a.Verdict, note, *a.Claim)
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return fmt.Errorf("write comparison: %w", err)
	}
	return nil
}
