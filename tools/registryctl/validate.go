package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

var (
	errProfile = errors.New("invalid JSON grouping profile")
	errPath    = errors.New("path does not match product ID")
	errProduct = errors.New("expected a Product")
	errEmpty   = errors.New("no matching products")
	errLink    = errors.New("symbolic links are not supported")
)

func validateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use: "validate", Short: "Validate local v0 Product manifests", Args: cobra.NoArgs,
		RunE: validateProducts,
	}
	cmd.Flags().String("profile", "", "reviewed JSON grouping evidence")
	cmd.Flags().String("history", "", "directory of retained product manifests")
	return cmd
}

func validateProducts(cmd *cobra.Command, _ []string) error {
	settings, err := config.Resolve(cmd.Flags())
	if err != nil {
		return fmt.Errorf("resolve settings: %w", err)
	}
	products, err := readTree(cmd.Context(), settings.Products, false)
	if err != nil {
		return err
	}
	historyPath := cmd.Flags().Lookup("history").Value.String()
	var history []registry.Product
	if historyPath != "" {
		history, err = readTree(cmd.Context(), historyPath, true)
		if err != nil {
			return err
		}
		if len(history) == 0 {
			return fmt.Errorf("history: %w", errEmpty)
		}
	}
	grouping, err := readGrouping(cmd.Flags().Lookup("profile").Value.String())
	if err != nil {
		return err
	}
	if err := registry.CheckCollection(products, history, grouping); err != nil {
		return fmt.Errorf("check product tree: %w", err)
	}
	var ids []string
	for _, product := range products {
		id := string(product.ID)
		if len(settings.Product) == 0 || slices.Contains(settings.Product, id) {
			ids = append(ids, id)
		}
	}
	if historyPath == "" {
		if _, err := fmt.Fprintln(
			cmd.ErrOrStderr(),
			"warning: no history supplied, historical ID reservations were not checked",
		); err != nil {
			return fmt.Errorf("write warning: %w", err)
		}
	}
	if len(ids) == 0 {
		return errEmpty
	}
	if settings.Format == "table" {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.Join(ids, "\n"))
	} else {
		err = json.NewEncoder(cmd.OutOrStdout()).Encode(map[string][]string{"products": ids})
	}
	if err != nil {
		return fmt.Errorf("write result: %w", err)
	}
	return nil
}

func readTree(ctx context.Context, root string, historical bool) ([]registry.Product, error) {
	return readProducts(ctx, root, historical, nil)
}

func readProducts(
	ctx context.Context,
	root string,
	historical bool,
	digests map[string]string,
) ([]registry.Product, error) {
	var products []registry.Product
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("validate: %w", err)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: %w", path, errLink)
		}
		if d.IsDir() || !slices.Contains([]string{".json", ".yaml", ".yml"}, filepath.Ext(path)) {
			return nil
		}
		product, err := readProduct(path, digests)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		id := string(product.ID)
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("resolve manifest: %w", err)
		}
		if !historical && filepath.ToSlash(strings.TrimSuffix(rel, filepath.Ext(rel))) != id {
			return fmt.Errorf("%s %s: %w", id, path, errPath)
		}
		products = append(products, product)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read product tree: %w", err)
	}
	return products, nil
}

func readGrouping(path string) (map[string]string, error) {
	if path == "" {
		return map[string]string{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read profile: %w", err)
	}
	if !jsontext.Value(raw).IsValid() {
		return nil, errProfile
	}
	var profile struct {
		Grouping map[string]string `json:"grouping"`
	}
	if err := json.Unmarshal(raw, &profile); err != nil {
		return nil, fmt.Errorf("decode profile: %w", err)
	}
	return profile.Grouping, nil
}

func readProduct(path string, digests map[string]string) (registry.Product, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return registry.Product{}, fmt.Errorf("read manifest: %w", err)
	}
	raw, err := registry.Validate(data)
	if err != nil {
		return registry.Product{}, fmt.Errorf("validate: %w", err)
	}
	var p registry.Product
	if err := json.Unmarshal(raw, &p); err != nil {
		return registry.Product{}, fmt.Errorf("decode Product: %w", err)
	}
	if p.Kind != "Product" {
		return registry.Product{}, errProduct
	}
	if digests != nil {
		digests[string(p.ID)] = fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	return p, nil
}
