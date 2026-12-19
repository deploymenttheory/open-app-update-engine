package main

import (
	"encoding/json"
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
	errProduct = errors.New("expected a Product")
	errEmpty   = errors.New("no matching products")
	errLink    = errors.New("symbolic links are not supported")
)

func validateCommand() *cobra.Command {
	return &cobra.Command{
		Use: "validate", Short: "Validate local v0 Product manifests", Args: cobra.NoArgs,
		RunE: validateProducts,
	}
}

func validateProducts(cmd *cobra.Command, _ []string) error {
	settings, err := config.Resolve(cmd.Flags())
	if err != nil {
		return fmt.Errorf("resolve settings: %w", err)
	}
	var ids []string
	err = filepath.WalkDir(settings.Products, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := cmd.Context().Err(); err != nil {
			return fmt.Errorf("validate: %w", err)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: %w", path, errLink)
		}
		if d.IsDir() || !slices.Contains([]string{".json", ".yaml", ".yml"}, filepath.Ext(path)) {
			return nil
		}
		id, err := readProduct(path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if len(settings.Product) == 0 || slices.Contains(settings.Product, id) {
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("check product tree: %w", err)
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

func readProduct(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read manifest: %w", err)
	}
	raw, err := registry.Validate(data)
	if err != nil {
		return "", fmt.Errorf("validate: %w", err)
	}
	var p registry.Product
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", fmt.Errorf("decode Product: %w", err)
	}
	if p.Kind != "Product" {
		return "", errProduct
	}
	return string(p.ID), nil
}
