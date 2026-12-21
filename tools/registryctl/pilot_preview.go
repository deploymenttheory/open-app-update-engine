package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/publication"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func (w worker) preview(ctx context.Context, items []observedItem, dest string) error {
	if len(items) == 0 || os.MkdirAll(filepath.Dir(dest), 0o700) != nil {
		return errPilot
	}
	dir, err := os.MkdirTemp(filepath.Dir(dest), ".pilot-*")
	if err != nil {
		return errStage
	}
	defer os.RemoveAll(dir)
	stamp := func(t time.Time) registry.UTC { return registry.UTC(t.UTC().Format(time.RFC3339Nano)) }
	now := time.Now()
	job := publication.Job{
		Schema:     "build/v1",
		Workspace:  filepath.Join(dir, "work"),
		Sequence:   1,
		Comparator: 1,
		Commit:     w.plan.Commit,
		Base:       "https://preview.invalid/",
		Generated:  stamp(now),
		Expires:    stamp(now.Add(24 * time.Hour)),
	}
	manifests := map[string][]byte{}
	batches := map[registry.ReleaseKey]registry.Batch{}
	for _, item := range items {
		o := item.Observation
		policy, err := w.all.lookup(o.Job, "")
		if err != nil || w.all.checkComparison(item, w.profile) != nil {
			return errStage
		}
		parts := strings.Split(o.Job.Claims[0].Target, "/")
		product := parts[0] + "/" + parts[1]
		key := registry.ReleaseKey{
			Product: registry.ProductID(product),
			Channel: registry.Slug(parts[2]),
			Version: registry.Text(o.Version),
		}
		admission, err := o.Admission(policy, key, item.Comparison)
		if err != nil || admission.Status != "bound" {
			return errPilot
		}
		batch := batches[key]
		batch.Key = key
		batch.Manifest = w.all.manifests[product]
		manifests[product] = batch.Manifest
		batch.At = job.Generated
		batch.Items = append(batch.Items, admission)
		batches[key] = batch
		job.Observations = append(job.Observations, o)
	}
	for _, batch := range batches {
		if _, err = registry.AppendRelease(ctx, job.Workspace, batch); err != nil {
			return fmt.Errorf("append pilot: %w", err)
		}
	}
	root := filepath.Join(dir, "preview")
	tree := filepath.Join(root, "registry")
	if _, err = publication.Build(ctx, job, manifests, tree); err != nil {
		return fmt.Errorf("build pilot: %w", err)
	}
	verification, err := publication.Verify(ctx, tree, time.Now())
	if err != nil {
		return fmt.Errorf("verify pilot: %w", err)
	}
	results := make([]outcome, 0, len(items))
	for _, item := range items {
		results = append(results, describe(item))
	}
	if writeSummary(filepath.Join(root, "reports"), w.plan, results) != nil {
		return errStage
	}
	if savePilotJSON(filepath.Join(root, "reports"), "verification.json", verification) != nil ||
		os.Rename(root, dest) != nil {
		return errStage
	}
	return nil
}

type outcome struct {
	Stage   string            `json:"stage,omitempty"`
	Target  string            `json:"target"`
	Status  string            `json:"status"`
	Version string            `json:"version,omitempty"`
	Pin     string            `json:"sha256,omitempty"`
	Sources map[string]string `json:"sources,omitempty"`
}

func describe(item observedItem) outcome {
	o := item.Observation
	result := outcome{
		Target:  o.Job.Claims[0].Target,
		Status:  o.Status,
		Sources: map[string]string{},
	}
	for _, f := range item.Comparison.Assertions {
		result.Sources[f.Catalogue] = f.Verdict
	}
	if result.Status == "pending" || result.Status == "hold" {
		result.Stage = "inspect"
		if o.Metadata == nil {
			result.Stage = "collect"
		}
	}
	if item.Comparison.Hold {
		result.Stage = "compare"
		result.Status = "hold"
	}
	if result.Status == "bound" {
		result.Pin = o.SHA256
		result.Version = o.Version
	}
	return result
}

type pilotSummary struct {
	Dispatch dispatch  `json:"dispatch"`
	Results  []outcome `json:"results"`
	Trusted  bool      `json:"trusted"`
}

func writeSummary(dir string, plan dispatch, results []outcome) error {
	report := pilotSummary{plan, results, false}
	if savePilotJSON(dir, "summary.json", report) != nil {
		return errStage
	}
	var md strings.Builder
	fmt.Fprintf(
		&md,
		"# Unsigned pilot %s\n\nCorrelation `%s`\n\nEngine `%s` · Products `%s`\n\nProfile `%s` · Fixture %t\n\n",
		plan.Run,
		plan.Correlation,
		plan.Engine,
		plan.Commit,
		plan.Profile,
		plan.Fixture,
	)
	md.WriteString(
		"| Target | Status | Outstanding stage | Version | SHA-256 |\n| --- | --- | --- | --- | --- |\n",
	)
	for _, r := range results {
		fmt.Fprintf(
			&md,
			"| %s | %s | %s | %s | %s |\n",
			r.Target,
			r.Status,
			r.Stage,
			r.Version,
			r.Pin,
		)
	}
	return writePrivate(dir, "summary.md", []byte(md.String()))
}
