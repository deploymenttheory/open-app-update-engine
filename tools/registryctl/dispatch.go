package main

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
)

var (
	runID = regexp.MustCompile("^[1-9][0-9]{0,19}$")
	uuid  = regexp.MustCompile("(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")
)

type selection struct {
	Product  string `json:"product"`
	Platform string `json:"platform"`
	Source   string `json:"source"`
}

var pilotTargets = []string{
	"microsoft/powershell/stable/macos/pkg-arm64",
	"microsoft/powershell/stable/windows/msi-x64",
	"mozilla/firefox/stable/macos/pkg",
	"mozilla/firefox/stable/windows/msi-x64",
}

func catalogues(target, source string) []string {
	var names []string
	if strings.Contains(target, "/windows/") {
		names = []string{"winget", "chocolatey"}
	} else if strings.HasPrefix(target, "mozilla/") {
		names = []string{"cask"}
	}
	if source == "" {
		return names
	}
	if slices.Contains(names, source) {
		return []string{source}
	}
	return nil
}

func vendor(target string) string {
	if strings.HasPrefix(target, "mozilla/") {
		return "json"
	}
	return "github"
}

func (s selection) targets() []string {
	var targets []string
	for _, target := range pilotTargets {
		if s.Product != "" && !strings.HasPrefix(target, s.Product+"/stable/") {
			continue
		}
		if s.Platform != "" && !strings.Contains(target, "/stable/"+s.Platform+"/") {
			continue
		}
		if s.Source != "" && s.Source != vendor(target) && len(catalogues(target, s.Source)) == 0 {
			continue
		}
		targets = append(targets, target)
	}
	return targets
}

func (d dispatch) valid(all policies) bool {
	if !runID.MatchString(d.Run) || !uuid.MatchString(d.Correlation) ||
		!commitID.MatchString(d.Engine) ||
		!commitID.MatchString(d.Commit) ||
		d.Profile != all.profile ||
		d.Tree != treeDigest(all) ||
		len(d.Targets) == 0 ||
		!slices.Equal(d.Targets, d.Filter.targets()) {
		return false
	}
	for _, t := range d.Targets {
		parts := strings.Split(t, "/")
		if all.manifests[parts[0]+"/"+parts[1]] == nil {
			return false
		}
	}
	return true
}

func treeDigest(all policies) string {
	h := sha256.New()
	for _, id := range []string{"microsoft/powershell", "mozilla/firefox"} {
		_, _ = h.Write(all.manifests[id])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func addIdentity(cmd *cobra.Command) {
	cmd.Flags().String("profile", "profiles/pilot.json", "reviewed collector profile")
	cmd.Flags().String("run-id", "", "pipeline run ID")
	cmd.Flags().String("engine-commit", "", "engine commit")
	cmd.Flags().String("products-commit", "", "public product commit")
	cmd.Flags().String("correlation", "", "correlation UUID")
}

func selected(cmd *cobra.Command, s config.Settings, all policies, offline bool) (dispatch, error) {
	if len(s.Product) > 1 || s.Channel != "" && s.Channel != "stable" {
		return dispatch{}, errStage
	}
	filter := selection{
		Platform: s.Platform,
		Source:   s.Source,
		Product:  strings.Join(s.Product, ""),
	}
	flag := func(name string) string { return cmd.Flags().Lookup(name).Value.String() }
	d := dispatch{
		Run:         flag("run-id"),
		Engine:      flag("engine-commit"),
		Commit:      flag("products-commit"),
		Correlation: flag("correlation"),
		Profile:     all.profile,
		Tree:        treeDigest(all),
		Fixture:     offline,
		Filter:      filter,
		Targets:     filter.targets(),
	}
	if !d.valid(all) {
		return dispatch{}, errStage
	}
	return d, nil
}

func dispatchCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dispatch",
		Short: "Pin the inputs and targets for a manual pilot",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := config.Resolve(cmd.Flags())
			if err != nil {
				return fmt.Errorf("config: %w", err)
			}
			all, err := loadPolicies(cmd, s)
			if err != nil {
				return err
			}
			offline, _ := cmd.Flags().GetBool("offline")
			plan, err := selected(cmd, s, all, offline)
			if err != nil {
				return err
			}
			return savePilotJSON(s.Output, "dispatch.json", plan)
		},
	}
	addIdentity(cmd)
	cmd.Flags().Bool("offline", false, "accept only fixture jobs")
	return cmd
}

func (d dispatch) forPlatform(platform string) []string {
	var targets []string
	for _, target := range d.Targets {
		if strings.Contains(target, "/stable/"+platform+"/") {
			targets = append(targets, target)
		}
	}
	return targets
}
