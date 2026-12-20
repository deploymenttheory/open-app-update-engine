//go:build !windows

package windows

import "context"

func Native(context.Context, string) ([]byte, error) { return nil, errNative }
