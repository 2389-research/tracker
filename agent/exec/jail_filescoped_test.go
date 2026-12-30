// ABOUTME: Tests for the file-scoped writable_paths glob classifier (#280).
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
		// File-scoped: a plain file path, or metachars only in the leaf.
		{"workspace/out.md", true},
		{"out.md", true},
		{"workspace/*.md", true},
		{"*.md", true},
		{"workspace/notes/*.txt", true},
		{"workspace/file?.md", true},
		{"workspace/file[ab].md", true},
		{"./workspace/out.md", true},
		// A metachar in a non-leaf segment without ** is still fail-closed
		// file-scoped: its static prefix names no directory.
		{"w*/out.md", true},

		// Directory-scoped: doubled star or explicit trailing slash.
		{"workspace/**", false},
		{".ai/sprints/**", false},
		{"**", false},
		{"**/suffix.md", false},
		{"prefix/**/suffix.md", false},
		{"dir/", false},
		{"workspace/sub/", false},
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
// generated literal paths: a plain path or leaf wildcard is file-scoped; the
// same path with /** or a trailing slash is directory-scoped.
func TestIsFileScopedGlob_Property_Rapid(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		p := genLiteralPath(t, "p")
		if !IsFileScopedGlob(p) {
			t.Fatalf("IsFileScopedGlob(%q) = false, want true (plain file path)", p)
		}
		if IsFileScopedGlob(p + "/**") {
			t.Fatalf("IsFileScopedGlob(%q) = true, want false (directory glob)", p+"/**")
		}
		if IsFileScopedGlob(p + "/") {
			t.Fatalf("IsFileScopedGlob(%q) = true, want false (trailing slash)", p+"/")
		}
		leaf := p + "/*.md"
		if !IsFileScopedGlob(leaf) {
			t.Fatalf("IsFileScopedGlob(%q) = false, want true (leaf wildcard)", leaf)
		}
	})
}

// TestGlobStaticPrefixDir pins the directory ancestor used in the refusal
// message (and by landlockDirForGlob): the static prefix before the first
// metachar, then its parent directory relative to the anchor.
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
		{"workspace/", "workspace"},
	}
	for _, tc := range cases {
		if got := GlobStaticPrefixDir(tc.glob); got != tc.want {
			t.Errorf("GlobStaticPrefixDir(%q) = %q, want %q", tc.glob, got, tc.want)
		}
	}
}
