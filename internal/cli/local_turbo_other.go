//go:build !linux && !darwin

package cli

import (
	"context"
	"errors"
	"io"
)

func runLocalTurbo(context.Context, []string, io.Writer, io.Writer) error {
	return errors.New("local-turbo requires Linux or macOS")
}
