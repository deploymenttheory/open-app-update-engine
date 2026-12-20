package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
)

var (
	errUnavailable = errors.New("source unavailable")
	errReplay      = errors.New(
		"discover requires --profile with either --fixture or --live and an explicit --source",
	)
)

func sourceSettings(cmd *cobra.Command) (config.Settings, error) {
	s, err := config.Resolve(cmd.Flags())
	if err != nil {
		return s, fmt.Errorf("resolve settings: %w", err)
	}
	if s.Source != "" && s.Source != "json" && s.Source != "github" &&
		!discovery.Supports(s.Source) {
		return s, fmt.Errorf("%w: %s", errUnavailable, s.Source)
	}
	return s, nil
}

func sourcesCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "sources",
		Short: "List available source adapters",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := sourceSettings(cmd)
			if err != nil {
				return err
			}
			type capability struct {
				Strategy string `json:"strategy"`
				Mode     string `json:"mode"`
			}
			entries := []capability{
				{"json", "fixture"},
				{"json", "live"},
				{"github", "fixture"},
				{"github", "live"},
			}
			for _, name := range discovery.Catalogues() {
				entries = append(entries, capability{name, discovery.Roles(name)})
			}
			list := make([]capability, 0, len(entries))
			for _, entry := range entries {
				if s.Source == "" || entry.Strategy == s.Source {
					list = append(list, entry)
				}
			}
			if s.Format == "table" {
				for _, entry := range list {
					if _, err = fmt.Fprintln(
						cmd.OutOrStdout(),
						entry.Strategy+"\t"+entry.Mode,
					); err != nil {
						break
					}
				}
			} else {
				err = json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"sources": list})
			}
			if err != nil {
				return fmt.Errorf("write sources: %w", err)
			}
			return nil
		},
	}
}

func discoverCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Discover candidates from a recording or an approved source",
		Args:  cobra.NoArgs,
		RunE:  discover,
	}
	cmd.Flags().String("profile", "", "reviewed collector profile")
	cmd.Flags().Bool("live", false, "request metadata from the selected source over HTTPS")
	cmd.Flags().String("fixture", "", "offline feed recording")
	return cmd
}

func discover(cmd *cobra.Command, _ []string) (retErr error) {
	s, err := sourceSettings(cmd)
	if err != nil {
		return err
	}
	r, err := openDiscovery(cmd, s)
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, r.Close()) }()
	products, err := readTree(cmd.Context(), s.Products, false)
	if err != nil {
		return err
	}
	if err := r.Validate(products); err != nil {
		return fmt.Errorf("validate: %w", err)
	}
	var feeds []discovery.FeedResult
	var failures []error
	for _, p := range products {
		if len(s.Product) > 0 && !slices.Contains(s.Product, string(p.ID)) {
			continue
		}
		for _, ch := range p.Channels {
			if s.Channel != "" && s.Channel != string(ch.ID) {
				continue
			}
			for _, f := range ch.Feeds {
				if s.Platform != "" && s.Platform != string(f.Platform) {
					continue
				}
				var d struct {
					Strategy string            `json:"strategy"`
					Params   map[string]string `json:"params"`
				}
				if json.Unmarshal(f.Discover, &d) != nil {
					return errUnavailable
				}
				name := s.Source
				if name == "" && d.Strategy == "derived" {
					name = d.Params["catalogue"]
				}
				var result discovery.FeedResult
				if discovery.Supports(name) {
					if !discovery.Platform(name, string(f.Platform)) {
						continue
					}
					result, err = r.Catalogue(cmd.Context(), s.Output, name, p, ch, f)
				} else {
					if name != "" && name != d.Strategy {
						continue
					}
					result, err = r.Discover(cmd.Context(), s.Output, p, ch, f)
				}
				if err != nil {
					failures = append(failures, fmt.Errorf("%s: %w", result.Key, err))
					continue
				}
				if len(result.Candidates) == 0 {
					if _, err := fmt.Fprintf(
						cmd.ErrOrStderr(),
						"%s: empty result, no new candidates\n",
						result.Key,
					); err != nil {
						return fmt.Errorf("write diagnostic: %w", err)
					}
				}
				feeds = append(feeds, result)
			}
		}
	}
	if len(feeds) == 0 {
		if len(failures) > 0 {
			return errors.Join(failures...)
		}
		return errEmpty
	}
	if err := writeFeeds(cmd, s.Format, feeds); err != nil {
		return err
	}
	return errors.Join(failures...)
}

func writeFeeds(cmd *cobra.Command, format string, feeds []discovery.FeedResult) error {
	if format == "table" {
		for _, f := range feeds {
			for _, r := range f.Candidates {
				if _, err := fmt.Fprintf(
					cmd.OutOrStdout(),
					"%s\t%s\t%s\n",
					r.Target,
					r.Version,
					r.URL,
				); err != nil {
					return fmt.Errorf("write table: %w", err)
				}
			}
		}
		return nil
	}
	if err := json.NewEncoder(cmd.OutOrStdout()).
		Encode(map[string]any{"feeds": feeds}); err != nil {
		return fmt.Errorf("write candidates: %w", err)
	}
	return nil
}

func openDiscovery(cmd *cobra.Command, s config.Settings) (*discovery.Replay, error) {
	profile := cmd.Flags().Lookup("profile").Value.String()
	fixture := cmd.Flags().Lookup("fixture").Value.String()
	live := cmd.Flags().Lookup("live").Value.String() == "true"
	if profile == "" || live == (fixture != "") || live && s.Source == "" {
		return nil, errReplay
	}
	var r *discovery.Replay
	var err error
	if live {
		r, err = discovery.OpenLive(profile, s.Source)
	} else {
		r, err = discovery.Open(profile, fixture)
	}
	if err != nil {
		return nil, fmt.Errorf("open replay: %w", err)
	}

	return r, nil
}
