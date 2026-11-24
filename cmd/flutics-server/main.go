package main

import (
	"os"
	"path/filepath"

	"github.com/meadow-platform/meadow/internal/servercmd"
)

func main() {
	os.Exit(servercmd.Run(filepath.Base(os.Args[0]), os.Args))
}