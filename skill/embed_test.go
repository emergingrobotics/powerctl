package skill

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// frontmatter returns SKILL.md's frontmatter lines and body, failing the test
// if the file does not open with a `---` ... `---` block.
func frontmatter(t *testing.T) (map[string]string, string) {
	t.Helper()
	data, err := fs.ReadFile(FS(), "SKILL.md")
	if err != nil {
		t.Fatalf("embedded SKILL.md: %v", err)
	}
	text := string(data)
	if !strings.HasPrefix(text, "---\n") {
		t.Fatal("SKILL.md must open with a --- frontmatter line")
	}
	rest := strings.TrimPrefix(text, "---\n")
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		t.Fatal("SKILL.md frontmatter has no closing --- line")
	}
	fields := map[string]string{}
	for _, line := range strings.Split(rest[:end], "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") {
			t.Fatalf("frontmatter line %q is not a single-line key: value", line)
		}
		fields[key] = strings.TrimSpace(value)
	}
	return fields, rest[end+len("\n---\n"):]
}

// The embedded skill is a conforming skill directory.
func TestEmbeddedSkill_conforms(t *testing.T) {
	fields, _ := frontmatter(t)

	if fields["name"] != Name {
		t.Errorf("frontmatter name = %q, want %q (the directory name)", fields["name"], Name)
	}
	if !regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`).MatchString(Name) {
		t.Errorf("skill name %q is not a valid store directory name", Name)
	}
	desc := fields["description"]
	if desc == "" || strings.HasPrefix(desc, ">") || strings.HasPrefix(desc, "|") {
		t.Errorf("description must be one inline line, got %q", desc)
	}
	// The directory spec only says the description SHOULD be short; 1024 is
	// the Agent Skills limit agents enforce.
	if len(desc) > 1024 {
		t.Errorf("description is %d characters; agents reject more than 1024", len(desc))
	}
}

// The skill is installed from a lone binary, so it must not point
// at files that only exist in this repository.
func TestEmbeddedSkill_isSelfContained(t *testing.T) {
	_, body := frontmatter(t)
	for _, ref := range []string{
		"docs/", "VISION.md", "CLAUDE.md", "README", "cmd/", "pkg/", "examples/",
		"make ", "the repo",
	} {
		if strings.Contains(body, ref) {
			t.Errorf("SKILL.md references %q, which is not inside the installed skill", ref)
		}
	}
}

// MD returns exactly what's embedded at SKILL.md, nothing added
// or stripped.
func TestMD_matchesEmbeddedFile(t *testing.T) {
	viaFS, err := fs.ReadFile(FS(), "SKILL.md")
	if err != nil {
		t.Fatalf("reading via FS(): %v", err)
	}
	viaMD, err := MD()
	if err != nil {
		t.Fatalf("MD(): %v", err)
	}
	if string(viaFS) != string(viaMD) {
		t.Error("MD() does not match the embedded SKILL.md byte-for-byte")
	}
}

// The skill directory carries nothing but the skill -- in
// particular not a Go source file.
func TestEmbeddedSkill_carriesNoGoSource(t *testing.T) {
	err := fs.WalkDir(FS(), ".", func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".go") {
			t.Errorf("skill directory contains Go source %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
