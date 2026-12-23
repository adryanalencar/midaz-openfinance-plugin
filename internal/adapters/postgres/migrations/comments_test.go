package migrations

import (
	"io/fs"
	"os"
	"strings"
	"testing"
)

// The migrator splits files on ";" without understanding comments, so a semicolon inside a comment
// turns the rest of the line into invalid SQL and the plugin does not start.
func TestCommentsHaveNoSemicolon(t *testing.T) {
	files, err := fs.Glob(os.DirFS("."), "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations found: %v", err)
	}
	for _, name := range files {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if _, comment, found := strings.Cut(line, "--"); found && strings.Contains(comment, ";") {
				t.Errorf("%s:%d has a semicolon inside a comment", name, i+1)
			}
		}
	}
}
