## fabricctl completion

Generate the autocompletion script for the specified shell

### Synopsis

Generate the autocompletion script for fabricctl for the specified shell.
See each sub-command's help for details on how to use the generated script.


### Options

```
  -h, --help   help for completion
```

### Options inherited from parent commands

```
      --confirm-unsafe-placement string   network name; required with --force when hosts are not local
      --dry-run                           print the plan without changing anything
      --export-updates                    write every channel config update to a bundle for review/multi-party signing instead of submitting it
  -f, --file string                       network definition (default "network.yaml")
      --force                             accept a non fault-tolerant orderer placement (same as consensus.placement.allowUnsafe)
  -o, --output string                     output format: text|json (default "text")
      --state-dir string                  state directory (default: .fabricctl next to network.yaml)
  -v, --verbose                           debug output
  -y, --yes                               do not ask for confirmation of destructive operations
```

### SEE ALSO

* [fabricctl](fabricctl.md)	 - Stand up and operate multi-host Hyperledger Fabric 3.x SmartBFT networks
* [fabricctl completion bash](fabricctl_completion_bash.md)	 - Generate the autocompletion script for bash
* [fabricctl completion fish](fabricctl_completion_fish.md)	 - Generate the autocompletion script for fish
* [fabricctl completion powershell](fabricctl_completion_powershell.md)	 - Generate the autocompletion script for powershell
* [fabricctl completion zsh](fabricctl_completion_zsh.md)	 - Generate the autocompletion script for zsh

