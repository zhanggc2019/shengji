package minutes

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestMigrateLegacyDatabaseWithWAL verifies that notes stored only in the old WAL survive the rename.
func TestMigrateLegacyDatabaseWithWAL(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), legacyDatabase)
	db, err := sql.Open("sqlite", fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema + "PRAGMA user_version=3; PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	const id, notes = "0123456789abcdef0123456789abcdef", "记录在 WAL 中的会议笔记"
	if _, err := db.Exec("INSERT INTO meetings(id,title,notes,created_at) VALUES(?,?,?,?)", id, "已有会议", notes, "2026-12-11T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	legacy := filepath.Join(root, legacyDatabase)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(fixture + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if suffix == "" && !bytes.Equal(before, data) {
			t.Fatal("fixture note was unexpectedly checkpointed")
		}
		if err = os.WriteFile(legacy+suffix, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		app, err := Open(root, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		meeting, err := app.getMeeting(id)
		app.Close()
		if err != nil || meeting.Notes != notes {
			t.Fatalf("notes were lost: %+v, %v", meeting, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, libraryDatabase)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy database was not renamed: %v", err)
	}
	if err := checkDatabaseSidecars(legacy); err != nil {
		t.Fatal(err)
	}
}
