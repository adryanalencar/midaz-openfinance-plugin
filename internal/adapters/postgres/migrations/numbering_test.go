package migrations

import (
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"testing"
)

var migrationName = regexp.MustCompile(`^(\d+)_[a-z0-9_]+\.(up|down)\.sql$`)

// Every migration version must be unique and sequential, with an up and a down file.
// Parallel branches used to pick the same number; golang-migrate would then fail at startup.
func TestMigrationVersionsAreUniqueAndSequential(t *testing.T) {
	entries, err := fs.ReadDir(MigrationFS, ".")
	if err != nil {
		t.Fatal(err)
	}

	files := map[string]string{} // "<version>.<direction>" -> file name
	maxVersion := 0
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			t.Errorf("unexpected migration file name %q", e.Name())
			continue
		}
		v, _ := strconv.Atoi(m[1])
		key := fmt.Sprintf("%d.%s", v, m[2])
		if prev, ok := files[key]; ok {
			t.Errorf("migration version %d (%s) used twice: %s and %s", v, m[2], prev, e.Name())
		}
		files[key] = e.Name()
		if v > maxVersion {
			maxVersion = v
		}
	}

	for v := 1; v <= maxVersion; v++ {
		for _, dir := range []string{"up", "down"} {
			if _, ok := files[fmt.Sprintf("%d.%s", v, dir)]; !ok {
				t.Errorf("missing migration %06d .%s.sql", v, dir)
			}
		}
	}
}
