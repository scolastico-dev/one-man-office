package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMemoryMigrationFromVersionFourteen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "omo.db")
	old, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations[:14] {
		if _, err := old.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := old.Exec(`PRAGMA user_version=14; INSERT INTO server_state(key,value) VALUES('keep','yes')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if userVersion(t, d) != SchemaVersion || SchemaVersion < 15 {
		t.Fatalf("schema %d, want %d", userVersion(t, d), SchemaVersion)
	}
	var value string
	if err := d.QueryRow(`SELECT value FROM server_state WHERE key='keep'`).Scan(&value); err != nil || value != "yes" {
		t.Fatalf("lost data: %q %v", value, err)
	}
	for _, q := range []string{
		`INSERT INTO memories(id,title,body,author_role,author_name,author_ticket,created_at) VALUES('m1','t','b','developer','edgar',3,'x')`,
		`INSERT INTO memory_projects(memory_id,project_id) VALUES('m1','api')`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// A memory's project rows follow its deletion, and a project row needs its memory.
	if _, err := d.Exec(`INSERT INTO memory_projects(memory_id,project_id) VALUES('nope','api')`); err == nil {
		t.Fatal("a project row without its memory was stored")
	}
	if _, err := d.Exec(`DELETE FROM memories WHERE id='m1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM memory_projects`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("project rows left: %d %v", n, err)
	}
}
