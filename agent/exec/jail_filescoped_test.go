// ABOUTME: Tests for the #280 bash-widening writable_paths glob classifier.
// ABOUTME: Pins which globs make the Bash tier broader than the in-process tier.
package exec

import (
	"testing"

	"pgregory.net/rapid"
)

func TestIsFileScopedGlob(t *testing.T) {
	cases := []struct {
		glob string
		want bool
	}{
		// Refused with bash (true): the Landlock bound is broader than the glob.
		// Plain file path, or leaf-only metachars.
		{"workspace/out.md", true},
		{"out.md", true},
		{"workspace/*.md", true},
		{"*.md", true},
		{"workspace/notes/*.txt", true},
		{"workspace/file?.md", true},
		{"workspace/file[ab].md", true},
		{"./workspace/out.md", true},
		// A metachar in a non-leaf segment without ** is refused too: its
		// static prefix names no directory (bound collapses to the anchor).
		{"w*/out.md", true},
		// Trailing slash: path.Clean collapses "dir/" to "dir", so the
		// Landlock bound is dir's parent (the anchor for a top-level dir).
		{"dir/", true},
		{"sub/dir/", true},
		// ** with a suffix: the first metachar is the leading **, so the bound
		// is the anchor (or the prefix's parent), not the matched set.
		{"**/x.md", true},
		{"a/**/b.md", true},
		{"prefix/**/suffix.md", true},

		// Accepted with bash (false): the glob's final segment is exactly **,
		// so the Landlock directory bound equals the matched subtree.
		{"**", false},
		{"workspace/**", false},
		{".ai/sprints/**", false},
		{"dir/**", false},
		{"./workspace/**", false},
		// Classified on the cleaned form (what Landlock sees): a trailing
		// slash or "/*." suffix on an already-** glob is still accepted.
		{"dir/**/", false},
		{"workspace/**/.", false},
	}
	for _, tc := range cases {
		t.Run(tc.glob, func(t *testing.T) {
			if got := IsFileScopedGlob(tc.glob); got != tc.want {
				t.Errorf("IsFileScopedGlob(%q) = %v, want %v", tc.glob, got, tc.want)
			}
		})
	}
}

// TestIsFileScopedGlob_Property_Rapid freezes the classifier rule over
// generated literal paths: only `<prefix>/**` (and bare `**`) is accepted
// with bash; plain paths, leaf wildcards, trailing slashes, and `**` with a
// suffix are all refused.
func TestIsFileScopedGlob_Property_Rapid(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		p := genLiteralPath(t, "p")
		if !IsFileScopedGlob(p) {
			t.Fatalf("IsFileScopedGlob(%q) = false, want true (plain file path)", p)
		}
		if IsFileScopedGlob(p + "/**") {
			t.Fatalf("IsFileScopedGlob(%q) = true, want false (directory glob)", p+"/**")
		}
		if !IsFileScopedGlob(p + "/") {
			t.Fatalf("IsFileScopedGlob(%q) = false, want true (trailing slash)", p+"/")
		}
		leaf := p + "/*.md"
		if !IsFileScopedGlob(leaf) {
			t.Fatalf("IsFileScopedGlob(%q) = false, want true (leaf wildcard)", leaf)
		}
		suffix := "**/" + p
		if !IsFileScopedGlob(suffix) {
			t.Fatalf("IsFileScopedGlob(%q) = false, want true (** with suffix)", suffix)
		}
		if IsFileScopedGlob("**") {
			t.Fatal("IsFileScopedGlob(\"**\") = true, want false (bare doublestar)")
		}
	})
}

// TestGlobStaticPrefixDir pins the directory ancestor used in the refusal
// message (and by landlockDirForGlob): the path.Clean'd glob, cut before its
// first metachar, then its parent directory relative to the anchor.
func TestGlobStaticPrefixDir(t *testing.T) {
	cases := []struct {
		glob string
		want string
	}{
		{"workspace/out.md", "workspace"},
		{"workspace/*.md", "workspace"},
		{"out.md", "."},
		{"*.md", "."},
		{"workspace/**", "workspace"},
		{"dir/", "."},
		{"dir", "."},
		{"sub/dir/", "sub"},
		{"**/x.md", "."},
		{"**", "."},
		{"a/**/b.md", "a"},
		{"w*/out.md", "."},
	}
	for _, tc := range cases {
		if got := GlobStaticPrefixDir(tc.glob); got != tc.want {
			t.Errorf("GlobStaticPrefixDir(%q) = %q, want %q", tc.glob, got, tc.want)
		}
	}
}
