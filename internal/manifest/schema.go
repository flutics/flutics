package manifest

import _ "embed"

// JSONSchema is the language-neutral manifest contract shared by API, CLI and MCP.
//
//go:embed schema.json
var JSONSchema []byte
