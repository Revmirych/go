// Package migrations embeds the Goose SQL migrations so that the migrate
// binary (and the Docker image) carries the schema with it.
package migrations

import "embed"

// FS holds every *.sql migration of the project.
//
//go:embed *.sql
var FS embed.FS
