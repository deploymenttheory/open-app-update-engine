package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/publication"
)

var errPreviewRequired = errors.New("unsigned verification requires --preview")

func verifyCommand(now time.Time) *cobra.Command {
	var input string
	var preview bool
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Check an unsigned preview against its local records",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !preview {
				return errPreviewRequired
			}
			result, err := publication.Verify(cmd.Context(), input, now)
			if err != nil {
				return fmt.Errorf("verify: %w", err)
			}
			if err = json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
				return fmt.Errorf("write preview report: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().
		StringVar(&input, "input", "", "local generation directory containing v0/index.json and records")
	cmd.Flags().BoolVar(&preview, "preview", false, "inspect untrusted unsigned data")
	return cmd
}
