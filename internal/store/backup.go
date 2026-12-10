package store

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Backups are copies of the database in the backups folder of the data
// directory, one file each: "daily-" and the time for those made regularly,
// "before-v" the version it was at and the time for those made before a
// migration changed it.
const (
	backupDir        = "backups"
	dailyPrefix      = "daily-"
	migrationPrefix  = "before-v"
	backupTimeFormat = "20060102-150405"
	// How many of the backups made before migrations are kept. They are few,
	// one per upgrade that changes the schema, so this is not a setting.
	keepMigrationBackups = 3
)

// Backup writes a consistent copy of the database into the backups folder
// and returns its path. VACUUM INTO copies from a snapshot, so it is safe
// while the database is in use, and the copy has no -wal or -shm file, being
// one file that can be put in place of unified.db. The copy is written under
// a temporary name and renamed, so a backup that is not whole is never taken
// for one.
func (s *Store) Backup() (string, error) {
	return s.backup(dailyPrefix, time.Now())
}

func (s *Store) backup(prefix string, now time.Time) (string, error) {
	dir := filepath.Join(s.dir, backupDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, prefix+now.Format(backupTimeFormat)+".db")
	tmp := path + ".tmp"
	os.Remove(tmp)
	if _, err := s.db.Exec(`VACUUM INTO ?`, tmp); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("backing up the database: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return path, nil
}

// BackupDaily makes a backup when the newest daily one is more than a day
// old, or there is none, and then deletes the oldest daily backups until
// keep remain. A keep of 0 does neither. It returns the path of the backup
// it made, or "" if it made none.
func (s *Store) BackupDaily(keep int) (string, error) {
	if keep <= 0 {
		return "", nil
	}
	var made string
	if last := s.lastBackup(dailyPrefix); last.IsZero() || time.Since(last) >= 24*time.Hour {
		path, err := s.backup(dailyPrefix, time.Now())
		if err != nil {
			return "", err
		}
		made = path
	}
	return made, s.pruneBackups(dailyPrefix, keep)
}

// LastBackup returns when the newest backup of any kind was made, or the zero
// time if there is none.
func (s *Store) LastBackup() time.Time {
	a, b := s.lastBackup(dailyPrefix), s.lastBackup(migrationPrefix)
	if b.After(a) {
		return b
	}
	return a
}

// backups lists the backups with a prefix, oldest first. The time is in
// their names, not the modification times of files, which copying a folder
// changes.
func (s *Store) backups(prefix string) []string {
	entries, err := os.ReadDir(filepath.Join(s.dir, backupDir))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, prefix) && strings.HasSuffix(n, ".db") && len(n) >= len(prefix)+len(backupTimeFormat)+3 && !e.IsDir() {
			out = append(out, n)
		}
	}
	// Names with a version in them, "before-v9-" and "before-v10-", do not
	// sort as they were made, so the time at the end decides.
	slices.SortFunc(out, func(a, b string) int {
		return strings.Compare(a[len(a)-len(backupTimeFormat)-3:], b[len(b)-len(backupTimeFormat)-3:])
	})
	return out
}

// lastBackup returns when the newest backup with a prefix was made, as its
// name says: the time is the last part of the name.
func (s *Store) lastBackup(prefix string) time.Time {
	names := s.backups(prefix)
	if len(names) == 0 {
		return time.Time{}
	}
	name := strings.TrimSuffix(names[len(names)-1], ".db")
	if len(name) < len(backupTimeFormat) {
		return time.Time{}
	}
	t, _ := time.ParseInLocation(backupTimeFormat, name[len(name)-len(backupTimeFormat):], time.Local)
	return t
}

// pruneBackups deletes the oldest backups with a prefix until keep remain.
func (s *Store) pruneBackups(prefix string, keep int) error {
	names := s.backups(prefix)
	var errs []error
	for len(names) > keep {
		errs = append(errs, os.Remove(filepath.Join(s.dir, backupDir, names[0])))
		names = names[1:]
	}
	return errors.Join(errs...)
}

// backupBeforeMigrating copies the database before a migration changes it,
// when it has data and is behind: that is when a bug in a migration, or in
// the version that follows, can do the most harm. A new database, or one
// that is up to date, is left alone.
func (s *Store) backupBeforeMigrating(migrations []migration) error {
	var version, tables int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	// Before versions were kept, a database with data was at version 0 too.
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'media'`).Scan(&tables); err != nil {
		return err
	}
	// A version this build does not know is for migrate to refuse.
	if version >= len(migrations) || (version == 0 && tables == 0) {
		return nil
	}
	path, err := s.backup(fmt.Sprintf("%s%d-", migrationPrefix, version), time.Now())
	if err != nil {
		return fmt.Errorf("not migrating the database without a backup of it: %w", err)
	}
	slog.Info("backed up the database before migrating it", "version", version, "backup", path)
	return s.pruneBackups(migrationPrefix, keepMigrationBackups)
}
