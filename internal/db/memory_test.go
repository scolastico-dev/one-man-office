package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
)

func TestMemoryMigration(t *testing.T) {
	for _, version := range []int{14, 15} {
		t.Run(fmt.Sprintf("from_version_%d", version), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "omo.db")
			old, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { old.Close() })
			for _, migration := range migrations[:version] {
				if _, err := old.Exec(migration); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := old.Exec(fmt.Sprintf(`PRAGMA user_version=%d; INSERT INTO server_state(key,value) VALUES('keep','yes')`, version)); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := old.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('memories','memory_projects')`).Scan(&n); err != nil || n != 0 {
				t.Fatalf("memory tables before version 16: %d %v", n, err)
			}
			if _, err := old.Exec(`INSERT INTO proxy_forwards(id,host,port,scheme,name,start_path,hide_browser_controls) VALUES('keep','127.0.0.1',5173,'http','dev','/',1)`); err != nil {
				t.Fatal(err)
			}
			wantFocus := 0
			if version == 15 {
				if _, err := old.Exec(`UPDATE proxy_forwards SET focus_existing_window=1 WHERE id='keep'`); err != nil {
					t.Fatal(err)
				}
				wantFocus = 1
			}
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			d, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if v := userVersion(t, d); v != 16 || SchemaVersion != 16 {
				t.Fatalf("schema %d, SchemaVersion %d, want 16", v, SchemaVersion)
			}
			var hidden, focus int
			if err := d.QueryRow(`SELECT hide_browser_controls,focus_existing_window FROM proxy_forwards WHERE id='keep'`).Scan(&hidden, &focus); err != nil || hidden != 1 || focus != wantFocus {
				t.Fatalf("forward options after migration: hidden=%d focus=%d, want 1,%d: %v", hidden, focus, wantFocus, err)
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
			if err := d.QueryRow(`SELECT COUNT(*) FROM memory_projects`).Scan(&n); err != nil || n != 0 {
				t.Fatalf("project rows left: %d %v", n, err)
			}
		})
	}
}
