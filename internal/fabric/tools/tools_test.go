package tools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestVerifyRejectsMismatch(t *testing.T) {
	if Verify([]byte("x"), "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881") != nil {
		t.Fatal("matching checksum rejected")
	}
	if Verify([]byte("y"), "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881") == nil {
		t.Fatal("mismatching checksum accepted")
	}
}

func TestExtractConfinedToDir(t *testing.T) {
	dir := t.TempDir()
	if err := extract(tarball(t, map[string]string{"bin/peer": "ok"}), dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "bin", "peer")); err != nil || string(b) != "ok" {
		t.Fatalf("extracted file: %q %v", b, err)
	}
	if err := extract(tarball(t, map[string]string{"../escape": "bad"}), dir); err == nil {
		t.Fatal("path traversal must be rejected")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); err == nil {
		t.Fatal("file escaped the extraction dir")
	}
}
