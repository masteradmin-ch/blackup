package conflict

import "testing"

func TestGitClass(t *testing.T) {
	for rel, want := range map[string]string{
		".git/index":               GitIndex,
		"a/b/.git/index":           GitIndex,
		".git/HEAD":                GitInternal,
		"a/.git/refs/heads/main":   GitInternal,
		"a/.git/packed-refs":       GitInternal,
		".git/modules/x/index":     GitInternal, // a submodule's; not the rule for the index
		".git/index/x":             GitInternal,
		".git/refs/heads/.git/idx": GitInternal,
		".gitignore":               "",
		"a.git/index":              "",
		"index":                    "",
		"a/.github/index":          "",
		".git":                     GitInternal, // a worktree's or submodule's pointer file
	} {
		if got := GitClass(rel); got != want {
			t.Errorf("GitClass(%q) = %q, want %q", rel, got, want)
		}
	}
}
