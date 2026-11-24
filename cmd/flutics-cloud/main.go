package main

import (
	"os"
	"path/filepath"

	"github.com/meadow-platform/meadow/internal/cloudcmd"
)

func main() {
	os.Exit(cloudcmd.Run(filepath.Base(os.Args[0]), os.Args))
}