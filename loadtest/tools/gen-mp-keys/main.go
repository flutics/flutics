// Writes load-test marketplace Ed25519 key material under loadtest/.mp-keys/
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	root := filepath.Join("loadtest", ".mp-keys")
	if err := os.MkdirAll(root, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	pub := priv.Public().(ed25519.PublicKey)
	if err := os.WriteFile(filepath.Join(root, "ed25519.pub"), pub, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	seed := priv.Seed()
	if err := os.WriteFile(filepath.Join(root, "ed25519.key"), seed, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("loadtest/.mp-keys/ed25519.{pub,key}")
}
