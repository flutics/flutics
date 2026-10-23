package updater

import "testing"

func TestSplitImageDockerHub(t *testing.T) {
	if reg, repo := splitImage("example/meadow"); reg != "docker.io" || repo != "example/meadow" {
		t.Fatalf("%s %s", reg, repo)
	}
	if reg, repo := splitImage("registry-1.docker.io/example/meadow:1.2.0"); reg != "registry-1.docker.io" || repo != "example/meadow" {
		t.Fatalf("%s %s", reg, repo)
	}
}

func TestNormalizeRegistryDockerHub(t *testing.T) {
	for _, in := range []string{"docker.io", "registry-1.docker.io", "index.docker.io"} {
		if normalizeRegistry(in) != "docker.io" {
			t.Fatalf("%s", in)
		}
	}
	if normalizeRegistry("ghcr.io") != "ghcr.io" {
		t.Fatal()
	}
}

func TestRegistryRouting(t *testing.T) {
	for _, img := range []string{"example/meadow", "registry-1.docker.io/example/meadow"} {
		reg, repo := splitImage(img)
		if normalizeRegistry(reg) != "docker.io" || repo != "example/meadow" {
			t.Fatal(img)
		}
	}
	reg, repo := splitImage("ghcr.io/org/meadow")
	if normalizeRegistry(reg) != "ghcr.io" || repo != "org/meadow" {
		t.Fatalf("%s %s", reg, repo)
	}
}
