package main

import (
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
	"github.com/deploymenttheory/open-app-update-engine/internal/publication"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

var errMatrix = errors.New("expected four stable targets from the full pilot dispatch")

func qualifyCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qualify",
		Short: "Check a complete four-target pilot artifact offline",
		Args:  cobra.NoArgs,
		RunE:  qualify,
	}
	addIdentity(cmd)
	cmd.Flags().String("input", "", "extracted pilot-preview with registry and reports")
	cmd.Flags().Bool("fixture", false, "require a controlled fixture report")
	return cmd
}

func qualify(cmd *cobra.Command, _ []string) error {
	s, err := config.Resolve(cmd.Flags())
	if err != nil || len(s.Product) > 0 || s.Source != "" || s.Platform != "" {
		return errMatrix
	}
	all, err := loadPolicies(cmd, s)
	if err != nil {
		return err
	}
	fixture, _ := cmd.Flags().GetBool("fixture")
	plan, err := selected(cmd, s, all, fixture)
	if err != nil {
		return err
	}
	root, _ := cmd.Flags().GetString("input")
	var summary pilotSummary
	if root == "" ||
		!readSummary(filepath.Join(root, "reports", "summary.json"), &summary) ||
		!reflect.DeepEqual(summary.Dispatch, plan) ||
		summary.Trusted ||
		len(summary.Results) != len(pilotTargets) {
		return errMatrix
	}
	views, verified, err := publication.ReadVerifiedViews(
		cmd.Context(),
		filepath.Join(root, "registry"),
		time.Now(),
	)
	if err != nil || verified.Expired || views.Index.ProductsCommit != plan.Commit {
		return errMatrix
	}
	if err = checkMatrix(summary, views, all); err != nil {
		return err
	}
	if err = json.NewEncoder(cmd.OutOrStdout()).Encode(summary); err != nil {
		return fmt.Errorf("write pilot check: %w", err)
	}
	return nil
}

// Absent or null markers must never take the zero value of a live run.
func readSummary(path string, summary *pilotSummary) bool {
	var raw json.RawMessage
	var markers struct {
		Dispatch struct {
			Fixture *bool `json:"fixture"`
		} `json:"dispatch"`
		Trusted *bool `json:"trusted"`
	}
	return decodePrivate(path, &raw) == nil &&
		jsonv2.Unmarshal(raw, summary, jsonv2.RejectUnknownMembers(true)) == nil &&
		json.Unmarshal(
			raw,
			&markers,
		) == nil && markers.Dispatch.Fixture != nil && markers.Trusted != nil
}

func checkMatrix(summary pilotSummary, views publication.VerifiedViews, all policies) error {
	rows := map[string]outcome{}
	for _, row := range summary.Results {
		if !slices.Contains(pilotTargets, row.Target) || row.Status != "bound" || row.Stage != "" ||
			rows[row.Target].Target != "" {
			return errMatrix
		}
		rows[row.Target] = row
	}
	for _, product := range views.Products {
		id := product.Product.ID
		manifest := registry.SHA256(fmt.Sprintf("%x", sha256.Sum256(all.manifests[string(id)])))
		for _, ch := range product.Channels {
			if ch.ID != "stable" || ch.Track != "stable" {
				return errMatrix
			}
			for _, latest := range ch.Latest {
				target := fmt.Sprintf("%s/stable/%s/%s", id, latest.Platform, latest.Artifact)
				row, ok := rows[target]
				if !ok {
					return errMatrix
				}
				release := views.Releases[latest.Release]
				if release.Product != id || release.Channel != ch.ID ||
					release.Version != latest.Version ||
					release.Revision.Number != latest.Revision ||
					row.Version != string(latest.Version) ||
					row.Pin != string(latest.SHA256) {
					return errMatrix
				}
				if err := checkFile(
					row,
					latest,
					release,
					manifest,
					product.Product.Platforms,
					views.Evidence,
				); err != nil {
					return fmt.Errorf("%s: %w", target, err)
				}
				delete(rows, target)
			}
		}
	}
	if len(rows) != 0 {
		return errMatrix
	}
	return nil
}

func checkFile(
	row outcome,
	latest registry.LatestEntry,
	release registry.ReleaseView,
	manifest registry.SHA256,
	platforms *registry.Platforms,
	evidence []registry.Evidence,
) error {
	arch, kind := "x64", "msi"
	if latest.Platform == "macos" {
		arch, kind = "universal", "pkg"
		if release.Product == "microsoft/powershell" {
			arch = "arm64"
		}
	}
	for _, file := range release.Artifacts {
		if file.ID != latest.Artifact || file.Platform != latest.Platform {
			continue
		}
		if string(file.Arch) != arch || file.Arch != latest.Arch || file.Type != kind ||
			file.ProductManifestSHA256 != manifest ||
			file.Digests.SHA256 != latest.SHA256 ||
			file.DigestOrigin != "computed" ||
			file.URL == nil ||
			!reflect.DeepEqual(file.URL, latest.URL) {
			return errMatrix
		}
		if !comparisons(row, file) {
			return errComparison
		}
		if !signed(file, platforms) || file.Platform == "macos" && !assessed(file, evidence) {
			return errNative
		}
		return nil
	}
	return errMatrix
}
