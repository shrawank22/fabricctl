// Package fabricctl exposes files embedded at the repository root (pinned versions and
// node/config templates) so they ship inside the single static binary.
package fabricctl

import "embed"

//go:embed versions.env
var VersionsEnv []byte

//go:embed all:templates
var Templates embed.FS
