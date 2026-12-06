package installskill

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const name = "demo"

func demoSkill() fstest.MapFS {
	return fstest.MapFS{
		"SKILL.md":      {Data: []byte("---\nname: demo\n---\nbody\n")},
		"refs/extra.md": {Data: []byte("extra\n")},
		"refs/.hidden":  {Data: []byte("dot\n")},
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// assertNoLeftovers fails if any staging or set-aside directory remains
// beside the store.
func assertNoLeftovers(t *testing.T, store string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(store))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".install-skill-") {
			t.Errorf("leftover staging entry %s", entry.Name())
		}
	}
}

// SM_DEFAULT_STORE_DIR wins when set, with no fallback when it is
// invalid; otherwise $HOME/skills, never the legacy XDG_DATA_HOME location.
func TestStorePath(t *testing.T) {
	cases := []struct {
		name          string
		storeDirSet   bool
		storeDir      string
		xdg, home     string
		want          string
		wantErrorText string
	}{
		{name: "xdg set is ignored", xdg: "/data", home: "/home/u", want: "/home/u/skills"},
		{name: "xdg unset", home: "/home/u", want: "/home/u/skills"},
		{name: "home relative", home: "rel/home", wantErrorText: "HOME"},
		{name: "nothing usable", wantErrorText: "HOME"},
		{name: "store dir absolute", storeDirSet: true, storeDir: "/team/skills", xdg: "/data", home: "/home/u", want: "/team/skills"},
		{name: "store dir tilde slash", storeDirSet: true, storeDir: "~/team", xdg: "/data", home: "/home/u", want: "/home/u/team"},
		{name: "store dir bare tilde", storeDirSet: true, storeDir: "~", xdg: "/data", home: "/home/u", want: "/home/u"},
		{name: "store dir cleaned", storeDirSet: true, storeDir: "/team//skills/", home: "/home/u", want: "/team/skills"},
		{name: "store dir empty", storeDirSet: true, storeDir: "", xdg: "/data", home: "/home/u", wantErrorText: storeDirVariable},
		{name: "store dir relative", storeDirSet: true, storeDir: "rel/skills", xdg: "/data", home: "/home/u", wantErrorText: storeDirVariable},
		{name: "store dir tilde user not expanded", storeDirSet: true, storeDir: "~other/skills", home: "/home/u", wantErrorText: storeDirVariable},
		{name: "store dir tilde without home", storeDirSet: true, storeDir: "~/team", wantErrorText: storeDirVariable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", tc.xdg)
			t.Setenv("HOME", tc.home)
			if tc.storeDirSet {
				t.Setenv(storeDirVariable, tc.storeDir)
			} else {
				clearVariable(t, storeDirVariable)
			}
			got, err := StorePath()
			if tc.wantErrorText != "" {
				if err == nil {
					t.Fatalf("StorePath() = %q, want an error naming %q", got, tc.wantErrorText)
				}
				if !strings.Contains(err.Error(), tc.wantErrorText) {
					t.Errorf("StorePath() error %q does not name %q", err, tc.wantErrorText)
				}
				return
			}
			if err != nil {
				t.Fatalf("StorePath() error = %v", err)
			}
			if got != tc.want {
				t.Errorf("StorePath() = %q, want %q", got, tc.want)
			}
		})
	}
}

// --dir expands a leading ~ and resolves a relative path against
// the current directory; an empty value is rejected.
func TestDirPath(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	cwd := t.TempDir()
	t.Chdir(cwd)
	cases := []struct{ in, want, wantErrorText string }{
		{in: "/abs/store", want: "/abs/store"},
		{in: "~", want: "/home/u"},
		{in: "~/team", want: "/home/u/team"},
		{in: "rel", want: filepath.Join(cwd, "rel")},
		{in: "~other/x", want: filepath.Join(cwd, "~other/x")},
		{in: "", wantErrorText: "--dir"},
	}
	for _, tc := range cases {
		got, err := DirPath(tc.in)
		if tc.wantErrorText != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErrorText) {
				t.Errorf("DirPath(%q) = %q, %v; want an error naming %q", tc.in, got, err, tc.wantErrorText)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("DirPath(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

// clearVariable unsets key for the duration of the test and restores its
// previous value afterwards; t.Setenv can only set, never unset.
func clearVariable(t *testing.T, key string) {
	t.Helper()
	// Registers t.Setenv's restore-on-cleanup before the unset below.
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
}

// A missing store is created and the whole skill
// directory, dotfiles included, is written.
func TestInstall_freshStore(t *testing.T) {
	store := filepath.Join(t.TempDir(), "skills")

	outcome, path, err := Install(demoSkill(), name, store, false)
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if outcome != Installed {
		t.Errorf("outcome = %v, want Installed", outcome)
	}
	if path != filepath.Join(store, name) {
		t.Errorf("path = %q, want %q", path, filepath.Join(store, name))
	}
	if got := readFile(t, filepath.Join(path, "refs", ".hidden")); got != "dot\n" {
		t.Errorf("bundled dotfile = %q", got)
	}
	info, err := os.Stat(filepath.Join(path, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("SKILL.md mode = %v, want 0644", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o755 {
		t.Errorf("skill dir mode = %v, want 0755", dirInfo.Mode().Perm())
	}
	assertNoLeftovers(t, store)
}

// An identical install is a no-op, with or without force.
func TestInstall_equivalentIsNoOp(t *testing.T) {
	store := filepath.Join(t.TempDir(), "skills")
	if _, _, err := Install(demoSkill(), name, store, false); err != nil {
		t.Fatal(err)
	}
	// Permissions are not part of equivalence.
	if err := os.Chmod(filepath.Join(store, name, "SKILL.md"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, force := range []bool{false, true} {
		outcome, _, err := Install(demoSkill(), name, store, force)
		if err != nil {
			t.Fatalf("force=%v: error = %v", force, err)
		}
		if outcome != Unchanged {
			t.Errorf("force=%v: outcome = %v, want Unchanged", force, outcome)
		}
	}
	info, err := os.Stat(filepath.Join(store, name, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Error("a no-op install rewrote the file")
	}
}

// A differing copy is refused without force and left alone.
func TestInstall_differingRefusedWithoutForce(t *testing.T) {
	store := filepath.Join(t.TempDir(), "skills")
	if _, _, err := Install(demoSkill(), name, store, false); err != nil {
		t.Fatal(err)
	}
	edited := filepath.Join(store, name, "SKILL.md")
	if err := os.WriteFile(edited, []byte("hand edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, err := Install(demoSkill(), name, store, false)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict", err)
	}
	if !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), store) {
		t.Errorf("error %q must name the skill and the store", err)
	}
	if got := readFile(t, edited); got != "hand edit\n" {
		t.Errorf("refused install changed the file to %q", got)
	}
	assertNoLeftovers(t, store)
}

// --force replaces a differing copy, including extra files.
func TestInstall_forceReplaces(t *testing.T) {
	store := filepath.Join(t.TempDir(), "skills")
	if _, _, err := Install(demoSkill(), name, store, false); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(store, name, "stray.txt")
	if err := os.WriteFile(extra, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	outcome, _, err := Install(demoSkill(), name, store, true)
	if err != nil {
		t.Fatalf("Install(force) error = %v", err)
	}
	if outcome != Replaced {
		t.Errorf("outcome = %v, want Replaced", outcome)
	}
	if _, err := os.Stat(extra); !errors.Is(err, os.ErrNotExist) {
		t.Error("replacement kept a file that is not in the skill")
	}
	same, err := Equivalent(demoSkill(), filepath.Join(store, name))
	if err != nil || !same {
		t.Errorf("after --force the directory is not equivalent (same=%v, err=%v)", same, err)
	}
	assertNoLeftovers(t, store)
}

// A plain file at the skill's name is a differing entry, not an error.
func TestInstall_fileAtTargetIsConflict(t *testing.T) {
	store := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, name), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := Install(demoSkill(), name, store, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict", err)
	}
	if _, _, err := Install(demoSkill(), name, store, true); err != nil {
		t.Fatalf("Install(force) error = %v", err)
	}
}

// Other store entries are untouched.
func TestInstall_leavesOtherSkillsAlone(t *testing.T) {
	store := filepath.Join(t.TempDir(), "skills")
	other := filepath.Join(store, "other", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := Install(demoSkill(), name, store, true); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("store has %d entries, want 2 (other + %s)", len(entries), name)
	}
	if got := readFile(t, other); got != "other\n" {
		t.Errorf("other skill changed to %q", got)
	}
}

// A store that is a symlink is written through, and staging
// happens beside its real location.
func TestInstall_symlinkedStore(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "dotfiles", "skills")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(data, "skills")
	if err := os.Symlink(real, store); err != nil {
		t.Fatal(err)
	}

	if _, _, err := Install(demoSkill(), name, store, false); err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(real, name, "SKILL.md")); err != nil {
		t.Errorf("skill not written into the real store: %v", err)
	}
	assertNoLeftovers(t, real)
}

// Stale leftovers from a crashed run are swept; a fresh one
// (possibly a concurrent install) is not.
func TestInstall_sweepsOnlyStaleLeftovers(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "skills")
	stale := filepath.Join(root, ".install-skill-demo.111")
	fresh := filepath.Join(root, ".install-skill-demo.222")
	unrelated := filepath.Join(root, ".install-skill-other.333")
	for _, dir := range []string{stale, fresh, unrelated} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	for _, dir := range []string{stale, unrelated} {
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}

	if _, _, err := Install(demoSkill(), name, store, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Error("stale leftover was not swept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("a fresh staging directory was swept; it may belong to a running install")
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Error("another skill's staging directory was swept")
	}
}

// A write failure leaves no partial directory in the store.
func TestInstall_unwritableStoreLeavesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	root := t.TempDir()
	store := filepath.Join(root, "skills")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(store, 0o755) })

	if _, _, err := Install(demoSkill(), name, store, false); err == nil {
		t.Fatal("Install() into a read-only store: error = nil")
	}
	if _, err := os.Lstat(filepath.Join(store, name)); !errors.Is(err, os.ErrNotExist) {
		t.Error("failed install left an entry in the store")
	}
	assertNoLeftovers(t, store)
}

func TestEquivalent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills")
	if _, _, err := Install(demoSkill(), name, dir, false); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(dir, name)

	same, err := Equivalent(demoSkill(), installed)
	if err != nil || !same {
		t.Fatalf("fresh install: same=%v err=%v, want true", same, err)
	}

	missing := demoSkill()
	missing["new.md"] = &fstest.MapFile{Data: []byte("n")}
	if same, _ := Equivalent(missing, installed); same {
		t.Error("a file missing from the install must make it non-equivalent")
	}

	if same, _ := Equivalent(demoSkill(), filepath.Join(dir, "absent")); same {
		t.Error("an absent directory must be non-equivalent")
	}
}
