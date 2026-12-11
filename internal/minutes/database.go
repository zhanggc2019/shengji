package minutes

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	libraryDatabase = "shengji.sqlite3"
	legacyDatabase  = "oddminutes.sqlite3"
)

// prepareLibraryDatabase resolves the database name while the caller holds the library lock.
func prepareLibraryDatabase(root string) (string, error) {
	current := filepath.Join(root, libraryDatabase)
	if _, err := os.Lstat(current); err == nil {
		return current, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := checkDatabaseSidecars(current); err != nil {
		return "", err
	}
	legacy := filepath.Join(root, legacyDatabase)
	if _, err := os.Lstat(legacy); errors.Is(err, os.ErrNotExist) {
		return current, nil
	} else if err != nil {
		return "", err
	}
	if err := consolidateDatabase(legacy); err != nil {
		return "", fmt.Errorf("迁移旧版会议库失败: %w", err)
	}
	if err := checkDatabaseSidecars(legacy); err != nil {
		return "", err
	}
	if err := os.Rename(legacy, current); err != nil {
		return "", fmt.Errorf("重命名会议库失败: %w", err)
	}
	return current, nil
}

// consolidateDatabase lets SQLite recover its journals and close the file before the rename.
func consolidateDatabase(path string) (err error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer func() { err = errors.Join(err, db.Close()) }()
	var schemaVersion int
	if err := db.QueryRow("PRAGMA schema_version").Scan(&schemaVersion); err != nil {
		return err
	}
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" {
		return errors.New("旧版会议库的日志尚未合并")
	}
	return nil
}

// checkDatabaseSidecars prevents associating a database with journal files from a different path.
func checkDatabaseSidecars(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); err == nil {
			return fmt.Errorf("会议库日志尚未清理: %s", filepath.Base(path)+suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
