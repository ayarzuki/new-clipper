// Package web embeds the ai-clipper UI (copied byte-for-byte) and its
// caption template file, which the render stage also reads.
package web

import "embed"

//go:embed static
var Static embed.FS

//go:embed static/caption-templates.json
var TemplatesJSON []byte
