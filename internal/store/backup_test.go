package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupDaily(t *testing.T) {
	st := open(t)
	st.AddEvent(EventAdded, 1, "Film", "")

	// Backups made on other days, as the ones kept by earlier runs.
	for d := 1; d <= 9; d++ {
		if _, err := st.backup(dailyPrefix, time.Now().AddDate(0, 0, -d)); err != nil {
			t.Fatal(err)
		}
	}
	// Made before a migration, they are not counted among the daily ones.
	if _, err := st.backup(fmt.Sprintf("%s%d-", migrationPrefix, 9), time.Now().AddDate(0, 0, -20)); err != nil {
		t.Fatal(err)
	}

	path, err := st.BackupDaily(7)
	if err != nil || path == "" {
		t.Fatalf("a day passed without a backup: %q, %v", path, err)
	}
	if n := len(st.backups(dailyPrefix)); n != 7 {
		t.Errorf("%d daily backups, want 7", n)
	}
	if n := len(st.backups(migrationPrefix)); n != 1 {
		t.Errorf("%d migration backups, want 1", n)
	}
	// The newest are the ones kept.
	if names := st.backups(dailyPrefix); names[len(names)-1] != filepath.Base(path) {
		t.Errorf("the newest backup is not last: %v", names)
	}
	if time.Since(st.LastBackup()) > time.Minute {
		t.Errorf("last backup at %v", st.LastBackup())
	}

	// Not again the same day.
	if path, err := st.BackupDaily(7); err != nil || path != "" {
		t.Errorf("a second backup the same day: %q, %v", path, err)
	}
	// 0 turns it off.
	if path, err := st.BackupDaily(0); err != nil || path != "" {
		t.Errorf("a backup with backups off: %q, %v", path, err)
	}
	if left, _ := filepath.Glob(filepath.Join(st.dir, backupDir, "*.tmp")); len(left) != 0 {
		t.Errorf("left over: %v", left)
	}
}

// restore puts a backup in place of the database of a new data directory,
// as the README says to do, and opens it.
func restore(t *testing.T, backup string) *Store {
	dir := t.TempDir()
	data, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unified.db"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestBackupIsWhole(t *testing.T) {
	st := open(t)
	st.AddEvent(EventAdded, 1, "Film", "")
	path, err := st.Backup()
	if err != nil {
		t.Fatal(err)
	}
	if ev, _ := restore(t, path).History(HistoryQuery{Limit: 5}); len(ev) != 1 || ev[0].Title != "Film" {
		t.Errorf("restored history: %+v", ev)
	}
}

func TestBackupBeforeMigrating(t *testing.T) {
	// A new database has nothing to lose, so it gets no backup.
	fresh := t.TempDir()
	st, err := Open(fresh)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := os.Stat(filepath.Join(fresh, backupDir)); err == nil {
		t.Error("a new database was backed up")
	}

	// One with data that is behind is copied first, as it was.
	dir := t.TempDir()
	old := rawDB(t, dir)
	if err := migrate(old, migrations[:3]); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO media (kind, tmdb_id, title, year) VALUES ('movie', 1, 'Film', 2020)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	names := st.backups(migrationPrefix)
	if len(names) != 1 || !strings.HasPrefix(names[0], "before-v3-") {
		t.Fatalf("backups: %v", names)
	}
	copyDir := t.TempDir()
	data, err := os.ReadFile(filepath.Join(dir, backupDir, names[0]))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copyDir, "unified.db"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	db := rawDB(t, copyDir)
	var title string
	if err := db.QueryRow(`SELECT title FROM media`).Scan(&title); err != nil || title != "Film" {
		t.Errorf("the backup holds %q, %v", title, err)
	}
	if v := version(t, db); v != 3 {
		t.Errorf("the backup is at version %d, want 3", v)
	}

	// Up to date now: opening again makes no more.
	st.Close()
	if st, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if n := len(st.backups(migrationPrefix)); n != 1 {
		t.Errorf("%d backups after opening an up to date database", n)
	}
}
