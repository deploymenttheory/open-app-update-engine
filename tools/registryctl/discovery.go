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
		"discover requires --profile with either --fixture or --live --source json",
	)
)

func sourceSettings(cmd *cobra.Command) (config.Settings, error) {
	s, err := config.Resolve(cmd.Flags())
	if err != nil {
		return s, fmt.Errorf("resolve settings: %w", err)
	}
	if s.Source != "" && s.Source != "json" {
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
			if s.Format == "table" {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "json\tfixture\njson\tlive")
			} else {
				err = json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"sources": []struct {
					Strategy string `json:"strategy"`
					Mode     string `json:"mode"`
				}{{"json", "fixture"}, {"json", "live"}}})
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
		Short: "Discover candidates from a recording or an approved vendor feed",
		Args:  cobra.NoArgs,
		RunE:  discover,
	}
	cmd.Flags().String("profile", "", "reviewed collector profile")
	cmd.Flags().Bool("live", false, "request approved vendor JSON metadata over HTTPS")
	cmd.Flags().String("fixture", "", "offline feed recording")
	return cmd
}

func discover(cmd *cobra.Command, _ []string) error {
	s, err := sourceSettings(cmd)
	if err != nil {
		return err
	}
	profile := cmd.Flags().Lookup("profile").Value.String()
	fixture := cmd.Flags().Lookup("fixture").Value.String()
	live := cmd.Flags().Lookup("live").Value.String() == "true"
	if profile == "" || live == (fixture != "") || live && s.Source != "json" {
		return errReplay
	}
	var r *discovery.Replay
	if live {
		r, err = discovery.OpenVendorJSON(profile)
	} else {
		r, err = discovery.Open(profile, fixture)
	}
	if err != nil {
		return fmt.Errorf("open replay: %w", err)
	}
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
					Strategy string `json:"strategy"`
				}
				if json.Unmarshal(f.Discover, &d) != nil {
					return errUnavailable
				}
				if s.Source != "" && s.Source != d.Strategy {
					continue
				}
				result, err := r.Discover(cmd.Context(), s.Output, p, ch, f)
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
