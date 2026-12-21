package main

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type platformJob struct {
	Dispatch dispatch       `json:"dispatch"`
	Platform string         `json:"platform"`
	Items    []observedItem `json:"items"`
}

// Examine decoded text including map keys and nested native evidence. The only
// query allowed in the pilot is the public GitHub release page selector.
var privateText = regexp.MustCompile(
	`(?i)(authorization|bearer[ ]|credential|private[ _-]key|password|secret|[?&](sig|token)|x-amz-|x-goog-|github_pat_|gh[pousr]_|https?://[^/ ]*@|[\x00-\x1f])`,
)

func portable(value any) bool {
	raw, err := json.Marshal(value)
	if err != nil {
		return false
	}
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	for {
		token, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			return true
		}
		if err != nil {
			return false
		}
		if token.Kind() != '"' {
			continue
		}
		text := token.String()
		if privateText.MatchString(text) ||
			strings.Contains(text, "?") &&
				text != "https://api.github.com/repos/PowerShell/PowerShell/releases?per_page=30&page=1" {
			return false
		}
	}
}

func (w worker) validateJob(job platformJob, platform string) error {
	expected := w.plan.forPlatform(platform)
	if !reflect.DeepEqual(job.Dispatch, w.plan) || job.Platform != platform || len(expected) == 0 ||
		len(expected) != len(job.Items) ||
		!portable(job) {
		return errStage
	}
	for i, item := range job.Items {
		o := item.Observation
		j := o.Job
		if j.Run != w.plan.Run || j.Commit != w.plan.Commit || j.Profile != w.plan.Profile ||
			len(j.Claims) != 1 ||
			j.Claims[0].Target != expected[i] ||
			len(j.Pins) != 0 ||
			j.Checksum != "" ||
			o.Metadata == nil ||
			describe(item).Status != "bound" {
			return errStage
		}
		if platform == "macos" && o.Metadata.Field != "pkg.version" ||
			platform == "windows" &&
				!slices.Contains(
					[]string{"", "msi.product_version", "msi.comments"},
					o.Metadata.Field,
				) {
			return errStage
		}
		if !w.plan.Fixture && !nativeChecks(platform, o.Metadata.Evidence) {
			return errStage
		}
		names := catalogues(expected[i], w.plan.Filter.Source)
		if len(names) != len(item.Comparison.Assertions) {
			return errStage
		}
		for k, a := range item.Comparison.Assertions {
			if a.Catalogue != names[k] || a.Failure != "" && a.Failure != "unavailable" ||
				a.Claim != nil && a.Claim.Target != expected[i] {
				return errStage
			}
		}
	}
	return nil
}

func nativeChecks(platform string, checks []json.RawMessage) bool {
	signature := false
	for _, raw := range checks {
		var evidence registry.Evidence
		if json.Unmarshal(raw, &evidence) != nil ||
			!strings.HasPrefix(string(evidence.Checker.Runner), platform+"/") {
			return false
		}
		if evidence.Check == "signature" && evidence.Result == "pass" {
			signature = true
		}
	}
	return signature
}

func (w worker) readJobs(dir string) ([]observedItem, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, errStage
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, errStage
	}
	items := make([]observedItem, 0, len(w.plan.Targets))
	for _, entry := range entries {
		platform := entry.Name()
		if !entry.IsDir() || !slices.Contains([]string{"macos", "windows"}, platform) {
			return nil, errStage
		}
		root := filepath.Join(dir, platform)
		files, err := os.ReadDir(root)
		if err != nil || len(files) != 1 || files[0].Name() != "observations.json" {
			return nil, errStage
		}
		var job platformJob
		if decodePrivate(filepath.Join(root, "observations.json"), &job) != nil ||
			w.validateJob(job, platform) != nil {
			return nil, errStage
		}
		items = append(items, job.Items...)
	}
	if len(items) != len(w.plan.Targets) {
		return nil, errStage
	}
	return items, nil
}

func joinJobs(cmd *cobra.Command, s config.Settings, dir, path string) (result error) {
	dest := filepath.Dir(filepath.Clean(s.Output))
	if filepath.Base(filepath.Clean(s.Output)) != "registry" || filepath.Base(dest) == "." {
		return errStage
	}
	var w worker
	defer func() {
		if result != nil {
			_ = writeSummary(
				filepath.Join(filepath.Dir(dest), "reports"),
				w.plan,
				[]outcome{{Target: "aggregate", Status: "failed", Stage: "build"}},
			)
		}
	}()
	all, err := loadPolicies(cmd, s)
	if err != nil {
		return errStage
	}
	var plan dispatch
	if decodePrivate(path, &plan) != nil || !plan.valid(all) {
		return errStage
	}
	w = worker{plan: plan, all: all, profile: cmd.Flags().Lookup("profile").Value.String()}
	items, err := w.readJobs(dir)
	if err != nil {
		return errPilot
	}
	if err = w.preview(cmd.Context(), items, dest); err != nil {
		return errPilot
	}
	return nil
}
