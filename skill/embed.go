// Package skill carries the agent skill that teaches the pctl CLI, embedded in
// the binary so `pctl install-skill` and `pctl print-skill` need nothing beside
// the executable (Skill Self-Installation Specification v0.7). The skill lives
// in pctl/ next to this file; Go cannot embed its own package directory, so an
// embed.go inside pctl/ would have to ship itself as part of the skill.
package skill

import (
	"embed"
	"io/fs"
)

// Name is the skill's name: its store directory and its SKILL.md frontmatter
// name.
const Name = "pctl"

//go:embed all:pctl
var embedded embed.FS

// FS returns the skill directory's contents, rooted at the directory itself.
func FS() fs.FS {
	sub, err := fs.Sub(embedded, Name)
	if err != nil {
		// Unreachable: Name is a valid path and the directive embeds it.
		panic(err)
	}
	return sub
}

// MD returns SKILL.md's exact embedded bytes, frontmatter and body.
func MD() ([]byte, error) {
	return fs.ReadFile(embedded, Name+"/SKILL.md")
}
