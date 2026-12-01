// Package versions parses the embedded versions.env, the single source of pinned versions.
package versions

import (
	"bufio"
	"bytes"
	"fmt"
	"runtime"
	"strings"

	root "github.com/your-org/fabricctl"
)

// BuildVersion is set via -ldflags at build time.
var BuildVersion = "dev"

// Pins holds every pinned version and image reference.
type Pins struct {
	Fabric, FabricCA, CouchDB string

	ImagePeer, ImageOrderer, ImageCA, ImageBaseOS, ImageCouchDB string
	ImageBusybox, ImagePrometheus, ImageGrafana                 string

	TarballURL    string
	TarballSHA256 map[string]string // key: "linux-amd64"
}

// Images returns every image reference that must be present on each host.
func (p Pins) Images() []string {
	return []string{p.ImagePeer, p.ImageOrderer, p.ImageCA, p.ImageBaseOS, p.ImageCouchDB, p.ImageBusybox}
}

// TarballFor returns the download URL and expected SHA256 for an OS/arch pair.
func (p Pins) TarballFor(goos, goarch string) (url, sha string, err error) {
	key := goos + "-" + goarch
	sha, ok := p.TarballSHA256[key]
	if !ok || sha == "" {
		return "", "", fmt.Errorf("no pinned Fabric tarball checksum for %s", key)
	}
	url = strings.NewReplacer("{os}", goos, "{arch}", goarch).Replace(p.TarballURL)
	return url, sha, nil
}

// Host returns the tarball for the machine fabricctl runs on.
func (p Pins) Host() (url, sha string, err error) { return p.TarballFor(runtime.GOOS, runtime.GOARCH) }

// Load parses the embedded versions.env.
func Load() (Pins, error) { return Parse(root.VersionsEnv) }

// MustLoad panics if the embedded file is invalid; it is validated by unit tests.
func MustLoad() Pins {
	p, err := Load()
	if err != nil {
		panic(err)
	}
	return p
}

// Parse parses KEY=VALUE lines; '#' starts a comment.
func Parse(data []byte) (Pins, error) {
	kv := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return Pins{}, fmt.Errorf("versions.env: invalid line %q", line)
		}
		kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	p := Pins{
		Fabric: kv["FABRIC_VERSION"], FabricCA: kv["FABRIC_CA_VERSION"], CouchDB: kv["COUCHDB_VERSION"],
		ImagePeer: kv["IMAGE_PEER"], ImageOrderer: kv["IMAGE_ORDERER"], ImageCA: kv["IMAGE_CA"],
		ImageBaseOS: kv["IMAGE_BASEOS"], ImageCouchDB: kv["IMAGE_COUCHDB"], ImageBusybox: kv["IMAGE_BUSYBOX"],
		ImagePrometheus: kv["IMAGE_PROMETHEUS"], ImageGrafana: kv["IMAGE_GRAFANA"],
		TarballURL:    kv["FABRIC_TARBALL_URL"],
		TarballSHA256: map[string]string{},
	}
	for _, plat := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"} {
		key := "FABRIC_TARBALL_SHA256_" + strings.ToUpper(strings.ReplaceAll(plat, "-", "_"))
		p.TarballSHA256[plat] = kv[key]
	}
	for name, img := range map[string]string{
		"IMAGE_PEER": p.ImagePeer, "IMAGE_ORDERER": p.ImageOrderer, "IMAGE_CA": p.ImageCA,
		"IMAGE_BASEOS": p.ImageBaseOS, "IMAGE_COUCHDB": p.ImageCouchDB, "IMAGE_BUSYBOX": p.ImageBusybox,
	} {
		if err := checkImageRef(img); err != nil {
			return Pins{}, fmt.Errorf("versions.env %s: %w", name, err)
		}
	}
	if p.Fabric == "" || p.TarballURL == "" {
		return Pins{}, fmt.Errorf("versions.env: FABRIC_VERSION and FABRIC_TARBALL_URL are required")
	}
	return p, nil
}

func checkImageRef(ref string) error {
	if ref == "" {
		return fmt.Errorf("missing")
	}
	name, digest, ok := strings.Cut(ref, "@sha256:")
	if !ok || len(digest) != 64 {
		return fmt.Errorf("%q must be pinned by digest (name:tag@sha256:...)", ref)
	}
	if strings.HasSuffix(name, ":latest") || !strings.Contains(name, ":") {
		return fmt.Errorf("%q must carry an explicit non-latest tag", ref)
	}
	return nil
}
