// Package config resolves operational settings for a single registryctl invocation.
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

// Settings contains only public job parameters.
type Settings struct {
	Config   string   `json:"config"`
	Products string   `json:"products"`
	Platform string   `json:"platform"`
	Channel  string   `json:"channel"`
	Source   string   `json:"source"`
	Output   string   `json:"output"`
	Format   string   `json:"format"`
	Product  []string `json:"product"`
}

// AddFlags registers the shared worker options.
func AddFlags(flags *pflag.FlagSet) {
	flags.String("config", "", "YAML job settings file")
	flags.String("products", "products", "path to the product tree")
	flags.String("platform", "", "platform filter (macos or windows)")
	flags.String("channel", "", "channel ID filter")
	flags.String("source", "", "source filter (json, github, winget, cask or chocolatey)")
	flags.String("output", "build", "job output directory")
	flags.String("format", "json", "output format (json or table)")
	flags.StringSlice("product", nil, "product ID to select (repeatable)")
}

// Resolve reads only the named settings file and explicitly bound environment.
func Resolve(flags *pflag.FlagSet) (Settings, error) {
	v := viper.New()
	for _, key := range []string{"config", "products", "product", "platform", "channel", "source", "output", "format"} {
		if err := v.BindPFlag(key, flags.Lookup(key)); err != nil {
			return Settings{}, fmt.Errorf("bind --%s: %w", key, err)
		}
		if err := v.BindEnv(key, "REGISTRY_"+strings.ToUpper(key)); err != nil {
			return Settings{}, fmt.Errorf("bind environment for %s: %w", key, err)
		}
	}
	path := v.GetString("config")
	if path != "" {
		if err := readFile(v, path); err != nil {
			return Settings{}, fmt.Errorf("read job settings: %w", err)
		}
	}
	products := v.GetStringSlice("product")
	if ids, ok := v.Get("product").(string); ok {
		products = strings.Split(ids, ",")
	}
	settings := Settings{
		Config:   path,
		Products: v.GetString("products"),
		Product:  append([]string{}, products...),
		Platform: v.GetString("platform"),
		Channel:  v.GetString("channel"),
		Source:   v.GetString("source"),
		Output:   v.GetString("output"),
		Format:   v.GetString("format"),
	}
	return settings, settings.validate()
}

var (
	errFile   = errors.New("expected one YAML mapping of job settings")
	errKey    = errors.New("unknown job setting")
	errField  = errors.New("invalid job setting")
	productID = regexp.MustCompile("^[a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9-]*$")
	slug      = regexp.MustCompile("^[a-z0-9][a-z0-9-]*$")
)

// Check the file before merging. Unknown keys and malformed lists must be
// rejected even if an environment variable or flag shadows them.
func readFile(v *viper.Viper, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open YAML: %w", err)
	}
	defer file.Close()

	decoder := yaml.NewDecoder(file)
	var fields map[string]any
	if decoder.Decode(&fields) != nil || fields == nil ||
		!errors.Is(decoder.Decode(new(any)), io.EOF) {
		return errFile
	}
	for key, value := range fields {
		switch key {
		case "product":
			ids, ok := value.([]any)
			if !ok {
				return fmt.Errorf("%w: product must be a list", errField)
			}
			for _, id := range ids {
				if _, ok := id.(string); !ok {
					return fmt.Errorf("%w: product must contain strings", errField)
				}
			}
		case "products", "platform", "channel", "source", "output", "format":
			if _, ok := value.(string); !ok {
				return fmt.Errorf("%w: %s must be a string", errField, key)
			}
		default:
			return errKey
		}
	}
	if err := v.MergeConfigMap(fields); err != nil {
		return fmt.Errorf("merge job settings: %w", err)
	}
	return nil
}

func (s Settings) validate() error {
	if s.Platform != "" && s.Platform != "macos" && s.Platform != "windows" {
		return fmt.Errorf("%w: platform must be macos or windows", errField)
	}
	if s.Format != "json" && s.Format != "table" {
		return fmt.Errorf("%w: format must be json or table", errField)
	}
	switch s.Source {
	case "", "json", "github", "winget", "cask", "chocolatey":
	default:
		return fmt.Errorf("%w: unsupported source", errField)
	}
	if s.Channel != "" && !slug.MatchString(s.Channel) {
		return fmt.Errorf("%w: invalid channel ID", errField)
	}
	for _, id := range s.Product {
		if !productID.MatchString(id) {
			return fmt.Errorf("%w: expected a vendor/product ID", errField)
		}
	}
	if s.Output == "" || s.Products == "" {
		return fmt.Errorf("%w: output and products must be nonempty paths", errField)
	}
	return nil
}
