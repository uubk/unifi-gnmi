package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/uubk/unifi-gnmi/specs/update/internal/manifest"
)

func main() {
	path := filepath.Join(os.Getenv("BUILD_WORKSPACE_DIRECTORY"), "specs", "releases.json")
	if err := manifest.Update(context.Background(), path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
