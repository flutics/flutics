package updater

import "testing"

func TestSplitImageDockerHub(t *testing.T) {
	if reg, repo := splitImage("example/flutics"); reg != "docker.io" || repo != "example/flutics" {
		t.Fatalf("%s %s", reg, repo)
	}
	if reg, repo := splitImage("registry-1.docker.io/example/flutics:1.2.0"); reg != "registry-1.docker.io" || repo != "example/flutics" {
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
	for _, img := range []string{"example/flutics", "registry-1.docker.io/example/flutics"} {
		reg, repo := splitImage(img)
		if normalizeRegistry(reg) != "docker.io" || repo != "example/flutics" {
			t.Fatal(img)
		}
	}
	reg, repo := splitImage("ghcr.io/org/flutics")
	if normalizeRegistry(reg) != "ghcr.io" || repo != "org/flutics" {
		t.Fatalf("%s %s", reg, repo)
	}
}
