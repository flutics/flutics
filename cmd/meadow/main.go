// Command meadow is the Meadow CLI shim (see cmd/flutics).
package main

import (
	"os"
	"path/filepath"

	"github.com/meadow-platform/meadow/internal/entry"
)

func main() {
	os.Exit(entry.RunCLI(filepath.Base(os.Args[0]), os.Args))
}