package main

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"os"
	"reflect"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func appendCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "append",
		Short: "Append one complete release revision from offline observations",
		Args:  cobra.NoArgs,
		RunE:  appendBatch,
	}
	cmd.Flags().String("input", "", "private append/v1 batch")
	cmd.Flags().String("profile", "", "reviewed collector profile")
	return cmd
}

type observedItem struct {
	Observation collection.Observation `json:"observation"`
	Comparison  discovery.Comparison   `json:"comparison"`
}

func appendBatch(cmd *cobra.Command, _ []string) error {
	settings, err := config.Resolve(cmd.Flags())
	if err != nil {
		return fmt.Errorf("append settings: %w", err)
	}
	all, err := loadPolicies(cmd, settings)
	if err != nil {
		return err
	}
	var job struct {
		Schema string              `json:"schema"`
		Key    registry.ReleaseKey `json:"key"`
		At     registry.UTC        `json:"at"`
		Items  []observedItem      `json:"items"`
	}
	input := cmd.Flags().Lookup("input").Value.String()
	info, err := os.Lstat(input)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return errStage
	}
	raw, err := os.ReadFile(input)
	if err != nil || jsonv2.Unmarshal(raw, &job, jsonv2.RejectUnknownMembers(true)) != nil ||
		job.Schema != "append/v1" {
		return errStage
	}
	batch := registry.Batch{
		Key:      job.Key,
		At:       job.At,
		Manifest: all.manifests[string(job.Key.Product)],
	}
	for _, item := range job.Items {
		policy, err := all.lookup(item.Observation.Job, settings.Platform)
		if err != nil {
			return err
		}
		if err = all.checkComparison(
			item,
			cmd.Flags().Lookup("profile").Value.String(),
		); err != nil {
			return err
		}
		admission, err := item.Observation.Admission(policy, job.Key, item.Comparison)
		if err != nil {
			return fmt.Errorf("resolve observation: %w", err)
		}
		batch.Items = append(batch.Items, admission)
	}
	_, err = registry.AppendRelease(cmd.Context(), settings.Output, batch)
	if err != nil {
		return fmt.Errorf("append: %w", err)
	}
	state, err := registry.ReadProgress(settings.Output, job.Key)
	if err != nil {
		return fmt.Errorf("read progress: %w", err)
	}
	summary := struct {
		Revision int64 `json:"revision"`
		Held     int   `json:"held"`
		Pending  int   `json:"pending"`
	}{state.Cursor, len(state.Held), len(state.Pending)}
	if err = json.NewEncoder(cmd.OutOrStdout()).Encode(summary); err != nil {
		return fmt.Errorf("write summary: %w", err)
	}
	return nil
}

func (all policies) checkComparison(item observedItem, profile string) error {
	report := item.Comparison
	assertions := make([]discovery.Assertion, len(report.Assertions))
	for i, f := range report.Assertions {
		assertions[i] = f.Assertion
	}
	verified, err := discovery.Reconcile(
		item.Observation.Job.Claims[0],
		assertions,
		profile,
		all.products,
	)
	if err != nil || !reflect.DeepEqual(verified, report) {
		return errStage
	}
	return nil
}
