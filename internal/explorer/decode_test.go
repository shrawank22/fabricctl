package explorer

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"
)

func TestDecodeGenesisConfigBlock(t *testing.T) {
	raw, err := os.ReadFile("../fabric/bftconfig/testdata/bft-genesis.block")
	if err != nil {
		t.Fatal(err)
	}
	var b cb.Block
	if err := proto.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	d, err := DecodeBlock(&b)
	if err != nil {
		t.Fatal(err)
	}
	if d.Number != 0 || !d.IsConfig || len(d.Transactions) != 1 {
		t.Fatalf("unexpected block summary: %+v", d.BlockSummary)
	}
	c := d.Transactions[0].Config
	if c == nil || c.ConsensusType != "BFT" || len(c.Consenters) != 4 || len(c.Orgs) != 2 {
		t.Fatalf("config summary: %+v", c)
	}
	if idx, err := lastConfigIndex(&b); err != nil || idx != 0 {
		t.Fatalf("last config index: %d %v", idx, err)
	}
}

func TestPrintable(t *testing.T) {
	if printable([]byte("put")) != "put" {
		t.Fatal("text must be shown as is")
	}
	if p := printable([]byte{0x00, 0x01, 0xff}); p != "0x0001ff" {
		t.Fatalf("binary must be hex, got %q", p)
	}
}

func TestSPAServing(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(dir+"/index.html", []byte("<title>app</title>"), 0o600)
	_ = os.MkdirAll(dir+"/assets", 0o700)
	_ = os.WriteFile(dir+"/assets/a.js", []byte("js"), 0o600)
	h := Handler(&Service{}, dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	// Nothing outside the web root may ever be served (a canonicalising redirect is fine).
	for _, p := range []string{"/../../etc/passwd", "/etc/passwd", "/..%2f..%2fetc/passwd"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if strings.Contains(rec.Body.String(), "root:") {
			t.Fatalf("%s escaped the web root", p)
		}
	}
	for path, want := range map[string]string{"/": "app", "/mychannel/blocks/3": "app", "/assets/a.js": "js", "/etc/passwd": "app"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: got %q", path, rec.Body.String())
		}
	}
}
