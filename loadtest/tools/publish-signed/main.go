// Signs and publishes one app dir to a workspace (cell load test).
package main

import (
	"crypto/ed25519"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/flutics/flutics/internal/bundler"
	"github.com/flutics/flutics/internal/client"
	"github.com/flutics/flutics/internal/marketplace"
)

func main() {
	dir := flag.String("dir", "", "app directory")
	ws := flag.String("workspace", "default", "workspace slug")
	kid := flag.String("kid", "loadtest-k1", "marketplace kid")
	keyFile := flag.String("key", "", "ed25519 seed file (32 bytes)")
	flag.Parse()
	if *dir == "" || *keyFile == "" {
		flag.Usage()
		os.Exit(2)
	}
	seed, err := os.ReadFile(*keyFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(seed) != ed25519.SeedSize {
		fmt.Fprintln(os.Stderr, "bad key length")
		os.Exit(1)
	}
	priv := ed25519.NewKeyFromSeed(seed)

	c := client.New(client.LoadConfig())

	man, err := os.ReadFile(filepath.Join(*dir, "flutics.yaml"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var bundle []byte
	if _, err := bundler.Entry(*dir); err == nil {
		bundle, err = bundler.Build(*dir, true)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	sha, sig := marketplace.SignTestBundle(priv, *kid, man, bundle)
	gitSHA, gitRef, repoURL := client.GitInfo(*dir)
	_, err = c.PublishBytes(*ws, man, bundle, client.PublishOptions{
		Trigger:              "cli",
		MarketplaceKid:       *kid,
		MarketplaceSignature: sig,
		GitSHA:               gitSHA,
		GitRef:               gitRef,
		RepoURL:              repoURL,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = sha
}