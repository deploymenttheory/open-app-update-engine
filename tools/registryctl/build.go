package main

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
	"github.com/deploymenttheory/open-app-update-engine/internal/publication"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func buildCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "build",
		Short: "Build a self-contained unsigned preview",
		Args:  cobra.NoArgs,
		RunE:  buildPreview,
	}
	cmd.Flags().String("expected", "", "dispatch.json required to combine native job directories")
	cmd.Flags().String("input", "", "private build/v1 generation settings and checks")
	cmd.Flags().String("profile", "", "reviewed grouping, context and notice profile")
	return cmd
}

func buildPreview(cmd *cobra.Command, _ []string) error {
	s, err := config.Resolve(cmd.Flags())
	if err != nil {
		return fmt.Errorf("build settings: %w", err)
	}
	path := cmd.Flags().Lookup("input").Value.String()
	if expected, _ := cmd.Flags().GetString("expected"); expected != "" {
		return joinJobs(cmd, s, path, expected)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read build input: %w", err)
	}
	var job publication.Job
	if err = jsonv2.Unmarshal(data, &job, jsonv2.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("decode build input: %w", err)
	}
	manifests := map[string][]byte{}
	products, err := readProducts(cmd.Context(), s.Products, false, manifests)
	if err != nil {
		return err
	}
	profilePath := cmd.Flags().Lookup("profile").Value.String()
	var profile struct {
		Contexts map[string]map[string]json.RawMessage `json:"contexts"`
		Grouping map[string]string                     `json:"grouping"`
		Reviews  map[string]string                     `json:"reviews"`
	}
	if profilePath != "" {
		raw, err := os.ReadFile(profilePath)
		if err != nil || jsonv2.Unmarshal(raw, &profile) != nil {
			return errProfile
		}
	}
	job.Contexts = profile.Contexts
	job.Reviews = profile.Reviews
	grouping := profile.Grouping
	if err = registry.CheckCollection(products, nil, grouping); err != nil {
		return fmt.Errorf("build product tree: %w", err)
	}
	report, err := publication.Build(cmd.Context(), job, manifests, s.Output)
	if err != nil {
		return fmt.Errorf("build preview: %w", err)
	}
	if err = json.NewEncoder(cmd.OutOrStdout()).Encode(report); err != nil {
		return fmt.Errorf("build report: %w", err)
	}
	return nil
}
