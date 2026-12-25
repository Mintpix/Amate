// Package amateskill embeds the bundled Amate skill document so the
// `amate skill install|status` CLI can ship it inside the binary.
package amateskill

import _ "embed"

// SKILL is the verbatim SKILL.md content of the bundled amate skill.
//
//go:embed SKILL.md
var SKILL string
