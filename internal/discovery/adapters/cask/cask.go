// Package cask reads one Homebrew Cask through the SDK.
package cask

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/deploymenttheory/go-sdk-brew/brew"
	"github.com/deploymenttheory/go-sdk-brew/brew/services/casks"
)

var (
	errCask      = errors.New("missing or ambiguous Cask variation")
	tokenPattern = regexp.MustCompile("^[a-z0-9][a-z0-9+@._-]*$")
)

type Claim struct{ URL, Version, SHA256, Tap, Variation string }

func Lookup(
	ctx context.Context,
	rt http.RoundTripper,
	token, arch, os, locale string,
) (Claim, error) {
	if !tokenPattern.MatchString(token) || os == "" {
		return Claim{}, errCask
	}
	client, err := brew.NewClient(
		"",
		brew.WithLogger(zap.NewNop()),
		brew.WithTransport(rt),
		brew.WithRetryCount(-1),
		brew.WithTimeout(20*time.Second),
	)
	if err != nil {
		return Claim{}, errCask
	}
	item, res, err := client.Casks.GetByName(ctx, token)
	if err != nil || res == nil || res.StatusCode() != 200 || item == nil || item.Token != token {
		return Claim{}, errCask
	}
	return selectVariant(item, arch, os, locale)
}

func selectVariant(item *casks.ResourceCask, arch, os, locale string) (Claim, error) {
	if len(item.Languages) > 0 && (len(item.Languages) != 1 || item.Languages[0] != locale) {
		return Claim{}, errCask
	}
	result := Claim{
		URL:       item.URL,
		Version:   item.Version,
		SHA256:    item.SHA256,
		Tap:       item.TapGitHead,
		Variation: "base",
	}
	names := map[string][]string{"arm64": {"arm64_" + os}, "x64": {os, "intel_" + os, "x86_64_" + os}, "universal": {os, "arm64_" + os, "intel_" + os}}[arch]
	if len(names) == 0 {
		return Claim{}, errCask
	}
	for key, value := range item.Variations {
		if !slices.Contains(names, key) {
			continue
		}
		if result.Variation != "base" || arch == "universal" {
			return Claim{}, errCask
		}
		override, ok := value.(map[string]any)
		if !ok {
			return Claim{}, errCask
		}
		for k, dst := range map[string]*string{"url": &result.URL, "version": &result.Version, "sha256": &result.SHA256} {
			if field, present := override[k]; present {
				text, ok := field.(string)
				if !ok {
					return Claim{}, errCask
				}
				*dst = text
			}
		}
		result.Variation = key
	}
	if result.SHA256 == "no_check" {
		result.SHA256 = ""
	}
	if result.SHA256 != "" {
		if pin, err := hex.DecodeString(result.SHA256); err != nil || len(pin) != 32 {
			return Claim{}, errCask
		}
	}
	if sha, err := hex.DecodeString(
		result.Tap,
	); err != nil || len(sha) != 20 || result.URL == "" ||
		strings.TrimSpace(result.Version) == "" {
		return Claim{}, errCask
	}
	return result, nil
}
