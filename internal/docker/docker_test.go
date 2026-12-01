package docker

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/your-org/fabricctl/internal/spec"
)

// fakeHost records docker invocations and answers `ps` with canned working dirs.
type fakeHost struct {
	psDirs []string
	calls  []string
}

func (f *fakeHost) Name() string                                                 { return "h1" }
func (f *fakeHost) Spec() *spec.Host                                             { return &spec.Host{Name: "h1"} }
func (f *fakeHost) DataDir() string                                              { return "/data" }
func (f *fakeHost) Run(context.Context, string, io.Reader) (string, error)       { return "", nil }
func (f *fakeHost) WriteFile(context.Context, string, []byte, os.FileMode) error { return nil }
func (f *fakeHost) ReadFile(context.Context, string) ([]byte, error)             { return nil, nil }
func (f *fakeHost) Docker(_ context.Context, _ io.Reader, args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	if args[0] == "ps" {
		return strings.Join(f.psDirs, "\n"), nil
	}
	return "", nil
}

func TestComposeRefusesForeignProject(t *testing.T) {
	ours := "/home/me/net/.fabricctl/compose"
	f := &fakeHost{psDirs: []string{ours, "/somewhere/else/.fabricctl/compose"}}
	c := New(f, "demo-h1", ours+"/h1.yaml")
	for name, op := range map[string]func() error{
		"up":             func() error { return c.Up(context.Background(), "svc") },
		"down -v":        func() error { return c.Down(context.Background(), true) },
		"rm":             func() error { return c.Remove(context.Background(), true, "svc") },
		"volume rm":      func() error { return c.RemoveVolumes(context.Background(), "v") },
		"project volume": func() error { return c.RemoveProjectVolumes(context.Background()) },
	} {
		f.calls = nil
		var fe *ErrForeignProject
		if err := op(); !errors.As(err, &fe) {
			t.Fatalf("%s must be refused on a foreign project, got %v", name, err)
		}
		for _, call := range f.calls {
			if !strings.HasPrefix(call, "ps ") {
				t.Fatalf("%s: no mutating docker call may run, ran %q", name, call)
			}
		}
	}
}

func TestComposeAllowsOwnOrEmptyProject(t *testing.T) {
	ours := "/home/me/net/.fabricctl/compose"
	for _, dirs := range [][]string{nil, {ours, ours}} {
		f := &fakeHost{psDirs: dirs}
		c := New(f, "demo-h1", ours+"/h1.yaml")
		if err := c.Down(context.Background(), true); err != nil {
			t.Fatalf("own/empty project must be allowed: %v", err)
		}
	}
}
