// Package evals holds the briefs that show how well the AI works, each with the
// result we expect. internal/eval runs them.
package evals

import _ "embed"

// Briefs is the list as JSON.
//
//go:embed briefs.json
var Briefs []byte
