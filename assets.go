package starcluster

import "embed"

// EmbeddedAssets bundles canonical Compose/Caddy templates, release lockfile,
// and server Tier 0 JSON Schema manifest directly into the single remctl binary.
//
//go:embed all:templates all:releases
var EmbeddedAssets embed.FS
