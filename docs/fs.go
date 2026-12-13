package docs

import "embed"

// FS embeds API specification documents such as openapi.yaml.
//
//go:embed openapi.yaml
var FS embed.FS
