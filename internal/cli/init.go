package cli

import (
	"fmt"
	"path/filepath"
	"sort"

	"github.com/spf13/cobra"

	"github.com/your-org/fabricctl/internal/scaffold"
)

func cmdInit() *cobra.Command {
	o := scaffold.Options{}
	c := &cobra.Command{
		Use:   "init <dir>",
		Short: "Create a new project: a commented network.yaml and a chaincode skeleton",
		Long: `Generates everything a Fabric project needs to start: you then only edit network.yaml and
write your chaincode. Default layout: 4 virtual hosts on this machine (development).`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if o.Name == "" {
				o.Name = filepath.Base(filepath.Clean(args[0]))
			}
			files, err := scaffold.Write(args[0], o)
			if err != nil {
				return err
			}
			sort.Strings(files)
			for _, f := range files {
				fmt.Printf("  created %s\n", filepath.Join(args[0], f))
			}
			fmt.Printf("\nNext: cd %s && fabricctl up\n", args[0])
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&o.Name, "name", "", "network name (default: directory name)")
	f.IntVar(&o.Orgs, "orgs", 2, "number of peer organisations")
	f.StringVar(&o.Channel, "channel", "main", "channel name")
	f.StringVar(&o.Chaincode, "chaincode", "assets", "chaincode name")
	f.StringSliceVar(&o.Hosts, "hosts", nil, "real host addresses (default: 4 virtual hosts on this machine)")
	f.StringVar(&o.SSHUser, "ssh-user", "", "SSH user for --hosts")
	f.BoolVar(&o.Decentralized, "decentralized", false, "each org also runs its own orderer org (needs >= 4 orgs)")
	return c
}
