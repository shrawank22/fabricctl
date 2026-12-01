package versions

import (
	"strings"
	"testing"
)

func TestEmbeddedVersionsValid(t *testing.T) {
	p, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.Fabric, "3.") {
		t.Fatalf("expected Fabric 3.x, got %s", p.Fabric)
	}
	for _, plat := range []string{"linux-amd64", "darwin-arm64"} {
		goos, goarch, _ := strings.Cut(plat, "-")
		url, sha, err := p.TarballFor(goos, goarch)
		if err != nil {
			t.Fatal(err)
		}
		if len(sha) != 64 || !strings.Contains(url, plat) {
			t.Fatalf("bad tarball pin for %s: %s %s", plat, url, sha)
		}
	}
}

func TestRejectsUnpinnedImages(t *testing.T) {
	for _, ref := range []string{"hyperledger/fabric-peer:latest@sha256:" + strings.Repeat("a", 64), "hyperledger/fabric-peer:3.1.5", ""} {
		if checkImageRef(ref) == nil {
			t.Errorf("expected %q to be rejected", ref)
		}
	}
}
