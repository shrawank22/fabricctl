package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// suite is one automated test suite. Scenario suites create their own networks under dedicated
// names (fctest-*), so they never touch a network the operator is running.
type suite struct {
	name, desc string
	run        func(repo string) error
}

func suites() []suite {
	goCmd := func(dir string, args ...string) error {
		c := exec.Command("go", args...)
		c.Dir, c.Stdout, c.Stderr = dir, os.Stdout, os.Stderr
		return c.Run()
	}
	script := func(name string) func(string) error {
		return func(repo string) error {
			self, err := os.Executable()
			if err != nil {
				return err
			}
			c := exec.Command("bash", filepath.Join(repo, "tests", "scenarios", name+".sh"))
			c.Dir, c.Stdout, c.Stderr = repo, os.Stdout, os.Stderr
			c.Env = append(os.Environ(), "FABRICCTL="+self)
			return c.Run()
		}
	}
	return []suite{
		{"unit", "Go unit tests: core packages and the example modules", func(repo string) error {
			for _, d := range []string{".", "examples/supply-chain/chaincode"} {
				if err := goCmd(filepath.Join(repo, d), "test", "-count=1", "./..."); err != nil {
					return err
				}
			}
			for _, d := range []string{"examples/supply-chain/client", "tests/fixtures/chaincode/kv"} {
				if err := goCmd(filepath.Join(repo, d), "vet", "./..."); err != nil {
					return err
				}
			}
			return nil
		}},
		{"single-operator", "network, BFT fault tolerance, peer/org/orderer add+remove, placement rules", script("single-operator")},
		{"multiparty", "four independent operators: definitions, bundles, co-signing, decentralised ordering", script("multiparty")},
		{"operations", "doctor, revoke, re-enrol, snapshots, restore, host migration, monitoring", script("operations")},
		{"supply-chain", "supply chain example end to end incl. state-based endorsement and a live org join", script("supply-chain")},
	}
}

// findRepo walks up from the working directory to the fabricctl source tree.
func findRepo() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if st, err := os.Stat(filepath.Join(dir, "tests", "scenarios")); err == nil && st.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("run `fabricctl test` inside the fabricctl source tree (tests/scenarios not found)")
		}
		dir = parent
	}
}

func cmdTest() *cobra.Command {
	var only []string
	var list bool
	c := &cobra.Command{
		Use:   "test",
		Short: "Run the automated test suites (unit + scenario networks under fctest-* names)",
		Long: `Runs fabricctl's automated suites from the source tree. Scenario suites create real networks
under dedicated names (fctest-*) and remove them afterwards; a full run takes about 25 minutes.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			all := suites()
			if list {
				for _, s := range all {
					fmt.Printf("%-16s %s\n", s.name, s.desc)
				}
				return nil
			}
			repo, err := findRepo()
			if err != nil {
				return err
			}
			want := map[string]bool{}
			known := map[string]bool{}
			for _, s := range all {
				known[s.name] = true
			}
			var unknown []string
			for _, s := range only {
				if !known[s] {
					unknown = append(unknown, s)
				}
				want[s] = true
			}
			if len(unknown) > 0 {
				return fmt.Errorf("unknown suite(s): %s (see --list)", strings.Join(unknown, ", "))
			}
			type result struct {
				name string
				took time.Duration
				err  error
			}
			var results []result
			for _, s := range all {
				if len(want) > 0 && !want[s.name] {
					continue
				}
				fmt.Printf("\n######## suite %s: %s\n", s.name, s.desc)
				start := time.Now()
				err := s.run(repo)
				results = append(results, result{s.name, time.Since(start).Round(time.Second), err})
			}
			fmt.Println()
			w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
			fmt.Fprintln(w, "SUITE\tRESULT\tTIME")
			failed := 0
			for _, r := range results {
				status := "PASS"
				if r.err != nil {
					status, failed = "FAIL", failed+1
				}
				fmt.Fprintf(w, "%s\t%s\t%s\n", r.name, status, r.took)
			}
			_ = w.Flush()
			if failed > 0 {
				return fmt.Errorf("%d suite(s) failed", failed)
			}
			return nil
		},
	}
	c.Flags().StringSliceVar(&only, "suite", nil, "run only these suites (repeatable): unit, single-operator, multiparty, operations, supply-chain")
	c.Flags().BoolVar(&list, "list", false, "list suites")
	return c
}
