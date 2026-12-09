package database

import (
	"io/fs"
	"strings"
	"testing"
)

func TestMigrations_AreEmbedded(t *testing.T) {
	files, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 3 {
		t.Fatalf("expected at least 3 embedded migrations, got %v", files)
	}
}

// Project ids are "<name slug>-" + a UUID (up to 61 chars), so the column created as VARCHAR(36)
// must be widened, both in the migrations and in the schema the integration tests load.
func TestMigrations_WidenProjectID(t *testing.T) {
	files, _ := fs.Glob(migrationsFS, "migrations/*.sql")
	for _, f := range files {
		b, _ := fs.ReadFile(migrationsFS, f)
		if strings.Contains(string(b), "ALTER TABLE projects MODIFY id VARCHAR(64)") {
			return
		}
	}
	t.Fatal("no migration widens projects.id to VARCHAR(64)")
}
