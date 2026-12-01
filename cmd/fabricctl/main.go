// Command fabricctl stands up and operates multi-host Hyperledger Fabric 3.x SmartBFT networks.
package main

import (
	"os"

	"github.com/your-org/fabricctl/internal/cli"
)

func main() { os.Exit(cli.Execute()) }
