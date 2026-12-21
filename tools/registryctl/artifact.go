package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
	"github.com/deploymenttheory/open-app-update-engine/internal/inspection/macos"
	"github.com/deploymenttheory/open-app-update-engine/internal/inspection/windows"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

var errStage = errors.New("invalid private artifact input")

func artifactCommand(name string, rt http.RoundTripper) *cobra.Command {
	return stageCommand(name, rt, nil)
}

func stageCommand(name string, rt http.RoundTripper, fixture collection.Inspector) *cobra.Command {
	cmd := &cobra.Command{
		Use:   name,
		Short: "Process one private artifact job",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return artifactStage(cmd, rt, fixture) },
	}
	cmd.Flags().String("input", "", "versioned private job or inspection handoff")
	cmd.Flags().String("profile", "", "reviewed collector profile")
	cmd.Flags().Int64("max-bytes", 1<<30, "maximum downloaded bytes")
	cmd.Flags().Duration("timeout", 2*time.Minute, "whole download deadline")
	return cmd
}

var (
	readMSI    windows.Read = windows.Native
	nativeRun  macos.Run    = macos.Native
	inspectors              = map[string]func(collection.Policy, string) collection.Inspector{
		"windows": func(p collection.Policy, digest string) collection.Inspector {
			return func(ctx context.Context, path string) (collection.Metadata, error) {
				return windows.Inspect(ctx, path, p, digest, currentVersion(), readMSI)
			}
		},
		"macos": func(p collection.Policy, digest string) collection.Inspector {
			return func(ctx context.Context, path string) (collection.Metadata, error) {
				return macos.Inspect(ctx, path, p, digest, currentVersion(), nativeRun)
			}
		},
	}
	commitID = regexp.MustCompile("^[a-f0-9]{40}$")
)

func artifactStage(cmd *cobra.Command, rt http.RoundTripper, fixture collection.Inspector) error {
	s, err := config.Resolve(cmd.Flags())
	if err != nil {
		return errStage
	}
	path := cmd.Flags().Lookup("input").Value.String()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return errStage
	}
	input, err := os.ReadFile(path)
	if err != nil {
		return errStage
	}
	var job collection.Job
	var h collection.Handoff
	if cmd.Name() == "inspect" {
		if jsonv2.Unmarshal(input, &h, jsonv2.RejectUnknownMembers(true)) != nil {
			return errStage
		}
		defer h.Discard()
		job = h.Observation.Job
	} else if jsonv2.Unmarshal(input, &job, jsonv2.RejectUnknownMembers(true)) != nil {
		return errStage
	}
	policy, err := jobPolicy(cmd, s, job)
	if err != nil {
		return err
	}
	var o collection.Observation
	if cmd.Name() == "collect" {
		limit, _ := cmd.Flags().GetInt64("max-bytes")
		deadline, _ := cmd.Flags().GetDuration("timeout")
		h, err = collection.Collect(cmd.Context(), rt, job, policy, limit, deadline)
		if err != nil {
			return fmt.Errorf("collect: %w", err)
		}
		o = h.Observation
	} else {
		inspect := fixture
		if handler := inspectors[s.Platform]; handler != nil && inspect == nil {
			inspect = handler(policy, h.Observation.SHA256)
		}
		o, err = collection.Inspect(cmd.Context(), h, policy, inspect)
		if err != nil {
			return fmt.Errorf("inspect: %w", err)
		}
	}
	if cmd.Context().Err() != nil {
		h.Discard()
		return errStage
	}
	if err := saveStage(cmd, s.Output, o, h); err != nil {
		h.Discard()
		return err
	}
	return nil
}

func saveStage(
	cmd *cobra.Command,
	output string,
	o collection.Observation,
	h collection.Handoff,
) error {
	if os.MkdirAll(output, 0o700) != nil {
		return errStage
	}
	raw, err := json.Marshal(o)
	if err != nil || writePrivate(output, cmd.Name()+".json", raw) != nil {
		return errStage
	}
	if cmd.Name() == "collect" && h.Ticket != "" {
		data, err := json.Marshal(h)
		if err != nil || writePrivate(output, "collection.json", data) != nil ||
			writePrivate(output, "inspect.json", data) != nil {
			return errStage
		}
	}
	if err := json.NewEncoder(cmd.OutOrStdout()).Encode(o); err != nil {
		return errStage
	}
	return nil
}

func jobPolicy(
	cmd *cobra.Command,
	s config.Settings,
	job collection.Job,
) (collection.Policy, error) {
	if s.Platform == "" {
		return collection.Policy{}, errStage
	}
	policies, err := loadPolicies(cmd, s)
	if err != nil {
		return collection.Policy{}, err
	}
	return policies.lookup(job, s.Platform)
}

type policies struct {
	products   []registry.Product
	manifests  map[string][]byte
	profile    string
	selections map[string]struct {
		Versions map[string]string `json:"versions"`
	}
}

func loadPolicies(cmd *cobra.Command, s config.Settings) (policies, error) {
	var all policies
	raw, err := os.ReadFile(cmd.Flags().Lookup("profile").Value.String())
	if err != nil {
		return all, errStage
	}
	var profile struct {
		Selections map[string]struct {
			Versions map[string]string `json:"versions"`
		} `json:"selections"`
		Grouping map[string]string `json:"grouping"`
	}
	if jsonv2.Unmarshal(raw, &profile) != nil {
		return all, errStage
	}
	all.profile = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	all.selections = profile.Selections
	all.manifests = map[string][]byte{}
	all.products, err = readProducts(cmd.Context(), s.Products, false, all.manifests)
	if err != nil || registry.CheckCollection(all.products, nil, profile.Grouping) != nil {
		return all, errStage
	}
	return all, nil
}

func (all policies) lookup(job collection.Job, platform string) (collection.Policy, error) {
	var p collection.Policy
	if job.Schema != "artifact/v1" || job.Run == "" || !commitID.MatchString(job.Commit) ||
		len(job.Claims) == 0 ||
		job.Profile != all.profile {
		return p, errStage
	}
	c := job.Claims[0]
	parts := strings.Split(c.Target, "/")
	if len(parts) != 5 || platform != "" && parts[3] != platform ||
		c.URLKind != "versioned" && c.URLKind != "rolling" {
		return p, errStage
	}
	p, err := targetPolicy(job, all.products, parts, all.selections[c.Target].Versions)
	p.Manifest = fmt.Sprintf("%x", sha256.Sum256(all.manifests[parts[0]+"/"+parts[1]]))
	return p, err
}

func targetPolicy(
	job collection.Job,
	products []registry.Product,
	parts []string,
	mapping map[string]string,
) (collection.Policy, error) {
	var p collection.Policy
	c := job.Claims[0]
	for _, product := range products {
		if string(product.ID) != parts[0]+"/"+parts[1] || product.Platforms == nil {
			continue
		}
		if parts[3] == "windows" && product.Platforms.Windows != nil {
			block := product.Platforms.Windows
			p = platformPolicy(block.DownloadHosts, block.Signing, block.VendorChecksum)
		} else if parts[3] == "macos" && product.Platforms.Macos != nil {
			block := product.Platforms.Macos
			p = platformPolicy(block.DownloadHosts, block.Signing, block.VendorChecksum)
		}
		for _, ch := range product.Channels {
			if string(ch.ID) != parts[2] {
				continue
			}
			p.Scheme = ch.VersionScheme
			p.Versions = mapping
			for _, feed := range ch.Feeds {
				if string(feed.Platform) != parts[3] {
					continue
				}
				for _, a := range feed.Artifacts {
					if string(a.ID) == parts[4] && a.URLKind != nil && *a.URLKind == c.URLKind &&
						a.Arch == c.Arch &&
						validClaims(job, p, a) {
						p.Spec = a
						p.FeedID = feed.ID
						if product.Name != nil {
							p.Name = string(*product.Name)
						}
						var source struct {
							Params map[string]string `json:"params"`
						}
						if json.Unmarshal(feed.Discover, &source) != nil {
							return p, errStage
						}
						p.Catalogue = source.Params["catalogue"]
						return p, nil
					}
				}
			}
		}
	}
	return p, errStage
}

func platformPolicy(
	hosts []string,
	signing json.RawMessage,
	checksum *registry.VendorChecksum,
) collection.Policy {
	var sign struct {
		Method string `json:"method"`
	}
	var file struct {
		URL   string `json:"url"`
		Asset string `json:"asset"`
		Repo  string `json:"repo"`
	}
	_ = json.Unmarshal(signing, &sign)
	if checksum != nil {
		_ = json.Unmarshal(*checksum, &file)
	}
	name := file.URL
	if file.Asset != "" {
		name = file.Repo + "/" + file.Asset
	}
	return collection.Policy{
		Signing:  signing,
		Hosts:    hosts,
		Unsigned: sign.Method == "none",
		Checksum: name,
	}
}

func validClaims(job collection.Job, p collection.Policy, a registry.ArtifactSpec) bool {
	first := job.Claims[0]
	if discovery.ApproveArtifact(first.URL, p.Hosts) != nil {
		return false
	}
	for _, c := range job.Claims {
		if c.Target != first.Target || c.Arch != first.Arch || c.Profile != job.Profile ||
			c.URL != first.URL ||
			c.URLKind != first.URLKind ||
			c.Ref == "" ||
			c.SeenAt.IsZero() ||
			registry.CheckVersionKey(p.Scheme, c.Version, nil) != nil {
			return false
		}
		if a.URL != nil && strings.ReplaceAll(*a.URL, "{version}", c.Version) != c.URL {
			return false
		}
		if first.URLKind == "versioned" && c.Version != first.Version {
			return false
		}
	}
	return true
}

func writePrivate(output, name string, data []byte) error {
	f, err := os.CreateTemp(output, ".artifact-*")
	if err != nil {
		return errStage
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if f.Close() != nil || err != nil || os.Rename(f.Name(), filepath.Join(output, name)) != nil {
		return errStage
	}
	return nil
}
