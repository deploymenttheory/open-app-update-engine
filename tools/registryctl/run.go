package main

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

var (
	errPilot     = errors.New("pilot incomplete")
	errDiscovery = errors.New("discover")
	errCompare   = errors.New("compare")
	errInspect   = errors.New("inspect")
)

type dispatch struct {
	Run         string    `json:"run"`
	Correlation string    `json:"correlation"`
	Engine      string    `json:"engine_commit"`   //nolint:tagliatelle // Match workflow inputs.
	Commit      string    `json:"products_commit"` //nolint:tagliatelle // Match workflow inputs.
	Profile     string    `json:"profile"`
	Fixture     bool      `json:"fixture"`
	Tree        string    `json:"tree"`
	Filter      selection `json:"filter"`
	Targets     []string  `json:"targets"`
}
type worker struct {
	sources          map[string]*discovery.Replay
	all              policies
	plan             dispatch
	settings         config.Settings
	profile, fixture string
}

func runCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Process the pilot on one platform",
		Args:  cobra.NoArgs,
		RunE:  runPilot,
	}
	addIdentity(cmd)
	cmd.Flags().Bool("live", false, "allow live sources and native inspection")
	cmd.Flags().String("fixture", "", "offline recordings directory")
	cmd.Flags().String("expected", "", "dispatch.json from the planning job")
	cmd.Flags().Bool("job-only", false, "export observations for aggregation")
	return cmd
}

func runPilot(cmd *cobra.Command, _ []string) error {
	s, err := config.Resolve(cmd.Flags())
	if err != nil || s.Platform == "" {
		return errStage
	}
	all, err := loadPolicies(cmd, s)
	if err != nil {
		return err
	}
	flag := func(name string) string { return cmd.Flags().Lookup(name).Value.String() }
	w := worker{all: all, settings: s, fixture: flag("fixture"), profile: flag("profile")}
	live, _ := cmd.Flags().GetBool("live")
	if live == (w.fixture != "") || live && !nativePlatform(s.Platform) {
		return errStage
	}
	if path := flag("expected"); path != "" {
		if decodePrivate(path, &w.plan) != nil || !w.plan.valid(all) ||
			w.plan.Fixture != (w.fixture != "") {
			return errStage
		}
	} else {
		w.plan, err = selected(cmd, s, all, w.fixture != "")
		if err != nil {
			return err
		}
	}
	expected := w.plan.forPlatform(s.Platform)
	if len(expected) == 0 {
		return errStage
	}
	w.sources = make(map[string]*discovery.Replay)
	defer func() {
		for _, r := range w.sources {
			_ = r.Close()
		}
	}()
	items := make([]observedItem, 0, len(expected))
	results := make([]outcome, 0, len(expected))
	complete := true
	for _, target := range expected {
		item, err := w.target(cmd.Context(), target)
		result := outcome{Target: target, Status: "failed", Stage: "collect"}
		if err != nil {
			for _, stage := range []error{errDiscovery, errCompare, errInspect} {
				if errors.Is(err, stage) {
					result.Stage = stage.Error()
				}
			}
		} else {
			result = describe(item)
			items = append(items, item)
		}
		complete = complete && result.Status == "bound"
		results = append(results, result)
	}
	if writeSummary(filepath.Join(s.Output, "reports"), w.plan, results) != nil || !complete ||
		len(items) != len(expected) {
		return errPilot
	}
	jobOnly, _ := cmd.Flags().GetBool("job-only")
	data := platformJob{Dispatch: w.plan, Platform: s.Platform, Items: items}
	if w.validateJob(data, s.Platform) != nil {
		return errPilot
	}
	if jobOnly {
		return savePilotJSON(filepath.Join(s.Output, "jobs", s.Platform), "observations.json", data)
	}
	if len(expected) != len(w.plan.Targets) {
		return errStage
	}
	return w.preview(cmd.Context(), items, filepath.Join(s.Output, "preview"))
}

func (w worker) target(ctx context.Context, target string) (observedItem, error) {
	for _, p := range w.all.products {
		for _, ch := range p.Channels {
			for _, f := range ch.Feeds {
				if len(f.Artifacts) == 1 &&
					fmt.Sprintf(
						"%s/%s/%s/%s",
						p.ID,
						ch.ID,
						f.Platform,
						f.Artifacts[0].ID,
					) == target {
					return w.observe(ctx, p, ch, f)
				}
			}
		}
	}
	return observedItem{}, errDiscovery
}

func (w worker) observe(
	ctx context.Context,
	p registry.Product,
	ch registry.Channel,
	f registry.Feed,
) (observedItem, error) {
	var item observedItem
	expected := fmt.Sprintf("%s/%s/%s/%s", p.ID, ch.ID, f.Platform, f.Artifacts[0].ID)
	var spec struct {
		Strategy string `json:"strategy"`
	}
	if json.Unmarshal(f.Discover, &spec) != nil || spec.Strategy != vendor(expected) {
		return item, errDiscovery
	}
	r, err := w.source(spec.Strategy)
	if err != nil {
		return item, errDiscovery
	}

	feed, err := r.Observe(ctx, w.settings.Output, p, ch, f)
	if err != nil || len(feed.Candidates) != 1 {
		return item, errDiscovery
	}
	c := feed.Candidates[0]
	var assertions []discovery.Assertion
	for _, name := range catalogues(c.Target, w.plan.Filter.Source) {
		assertion := discovery.Assertion{Catalogue: name, Failure: "unavailable"}
		result, lookupErr := w.lookup(ctx, name, p, ch, f)
		if lookupErr == nil && len(result.Candidates) == 1 {
			assertion = discovery.Assertion{Catalogue: name, Claim: &result.Candidates[0]}
		}
		assertions = append(assertions, assertion)
	}
	item.Comparison, err = discovery.Reconcile(c, assertions, w.profile, w.all.products)
	if err != nil {
		return item, errCompare
	}
	job := collection.Job{
		Schema:  "artifact/v1",
		Run:     w.plan.Run,
		Commit:  w.plan.Commit,
		Profile: w.plan.Profile,
		Claims:  feed.Candidates,
	}
	policy, err := w.all.lookup(job, w.settings.Platform)
	if err != nil {
		return item, err
	}
	item.Observation, err = w.inspect(ctx, job, policy)
	return item, err
}

// The fixture transport never delegates to an HTTP client.
type recording struct {
	Content string `json:"content"`
	Version string `json:"version"`
}

func (r recording) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode:    http.StatusOK,
		ContentLength: int64(len(r.Content)),
		Body:          io.NopCloser(strings.NewReader(r.Content)),
	}, nil
}

func decodePrivate(path string, value any) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return errStage
	}
	data, err := os.ReadFile(path)
	if err != nil || jsonv2.Unmarshal(data, value, jsonv2.RejectUnknownMembers(true)) != nil {
		return errStage
	}
	return nil
}

func savePilotJSON(dir, name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil || os.MkdirAll(dir, 0o700) != nil {
		return errStage
	}
	return writePrivate(dir, name, data)
}

func nativePlatform(platform string) bool {
	return platform == "macos" && runtime.GOOS == "darwin" ||
		platform == "windows" && runtime.GOOS == "windows"
}

func (w worker) source(name string) (*discovery.Replay, error) {
	if cached := w.sources[name]; cached != nil {
		return cached, nil
	}
	var r *discovery.Replay
	var err error
	if w.fixture != "" {
		r, err = discovery.Open(w.profile, filepath.Join(w.fixture, "feeds.json"))
	} else {
		r, err = discovery.OpenLive(w.profile, name)
	}
	if err != nil {
		return nil, errStage
	}
	w.sources[name] = r
	return r, nil
}

func (w worker) lookup(
	ctx context.Context,
	name string,
	p registry.Product,
	ch registry.Channel,
	f registry.Feed,
) (discovery.FeedResult, error) {
	r, err := w.source(name)
	if err != nil {
		return discovery.FeedResult{}, err
	}

	result, err := r.Catalogue(ctx, w.settings.Output, name, p, ch, f)
	if err != nil {
		return result, errStage
	}
	return result, nil
}

func (w worker) inspect(
	ctx context.Context,
	job collection.Job,
	policy collection.Policy,
) (collection.Observation, error) {
	var empty collection.Observation
	var rt http.RoundTripper
	var fixture collection.Inspector
	if w.fixture != "" {
		var files map[string]recording
		if decodePrivate(filepath.Join(w.fixture, "artifacts.json"), &files) != nil {
			return empty, errStage
		}
		file, ok := files[job.Claims[0].Target]
		if !ok {
			return empty, errStage
		}
		rt = file
		fixture = func(context.Context, string) (collection.Metadata, error) {
			field := "pkg.version"
			if policy.Spec.Type == "msi" {
				field = "msi.product_version"
			}
			return collection.Metadata{
				Version: file.Version,
				Field:   field,
				Pending: file.Version == "",
			}, nil
		}
	}
	work, err := os.MkdirTemp(w.settings.Output, ".work-*")
	if err != nil {
		return empty, errStage
	}
	defer os.RemoveAll(work)
	if savePilotJSON(work, "job.json", job) != nil {
		return empty, errStage
	}
	invoke := func(stage, input string) error {
		//nolint:contextcheck // ExecuteContext passes the parent to Cobra's callback.
		cmd := stageCommand(stage, rt, fixture)
		config.AddFlags(cmd.PersistentFlags())
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(
			[]string{
				"--input",
				filepath.Join(work, input),
				"--output",
				work,
				"--platform",
				w.settings.Platform,
				"--profile",
				w.profile,
				"--products",
				w.settings.Products,
			},
		)
		return cmd.ExecuteContext(ctx)
	}
	var result collection.Observation
	if invoke("collect", "job.json") != nil ||
		decodePrivate(filepath.Join(work, "collect.json"), &result) != nil {
		return empty, errPilot
	}
	if result.Status == "hold" {
		return result, nil
	}
	if invoke("inspect", "collection.json") != nil ||
		decodePrivate(filepath.Join(work, "inspect.json"), &result) != nil {
		return empty, errInspect
	}
	return result, nil
}
