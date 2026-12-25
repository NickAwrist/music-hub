// Package store persists songs, playlists, library entries, and paired devices in SQLite.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

// migrations are applied in order; PRAGMA user_version counts those done.
var migrations = []string{`
CREATE TABLE songs (
	id           TEXT PRIMARY KEY,
	title        TEXT NOT NULL,
	artist       TEXT NOT NULL,
	album        TEXT NOT NULL,
	duration_ms  INTEGER NOT NULL,
	release_year INTEGER NOT NULL,
	version      TEXT NOT NULL
);
CREATE TABLE song_sources (
	song_id     TEXT NOT NULL REFERENCES songs(id),
	position    INTEGER NOT NULL,
	provider    INTEGER NOT NULL,
	external_id TEXT NOT NULL,
	album       TEXT NOT NULL,
	artwork_url TEXT NOT NULL,
	PRIMARY KEY (song_id, position),
	UNIQUE (provider, external_id)
);
CREATE TABLE playlists (
	id       TEXT PRIMARY KEY,
	name     TEXT NOT NULL,
	revision INTEGER NOT NULL,
	link     TEXT -- JSON, NULL when not linked
);
CREATE TABLE playlist_entries (
	id          TEXT PRIMARY KEY,
	playlist_id TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
	position    INTEGER NOT NULL,
	song_id     TEXT NOT NULL REFERENCES songs(id),
	state       INTEGER NOT NULL,
	note        TEXT NOT NULL,
	UNIQUE (playlist_id, position)
);
CREATE TABLE devices (
	id        TEXT PRIMARY KEY,
	name      TEXT NOT NULL,
	key_hash  TEXT NOT NULL UNIQUE,
	paired_at INTEGER NOT NULL
);`, `
-- detailed is set once Apple was asked about a song, whatever came of it.
ALTER TABLE song_sources ADD COLUMN detailed INTEGER NOT NULL DEFAULT 0;
CREATE INDEX playlist_entries_song ON playlist_entries (song_id);
ALTER TABLE playlists ADD COLUMN sending TEXT; -- JSON, NULL when nothing is under way`, `
ALTER TABLE songs ADD COLUMN library_since INTEGER; -- NULL when not in the library
ALTER TABLE songs ADD COLUMN cover TEXT NOT NULL DEFAULT ''; -- an image the hub keeps
ALTER TABLE playlists ADD COLUMN cover_image TEXT NOT NULL DEFAULT '';
ALTER TABLE playlists ADD COLUMN cover_song TEXT REFERENCES songs(id);
CREATE INDEX songs_library ON songs (library_since) WHERE library_since IS NOT NULL;
CREATE TABLE library (revision INTEGER NOT NULL); -- one row
INSERT INTO library VALUES (1);
-- The ids a phone's own library has for songs.
CREATE TABLE library_ids (
	provider   INTEGER NOT NULL,
	library_id TEXT NOT NULL,
	song_id    TEXT NOT NULL REFERENCES songs(id),
	PRIMARY KEY (provider, library_id)
);
CREATE INDEX library_ids_song ON library_ids (song_id);
-- Every song in a playlist is in the library. Nothing says when it was added, but
-- one in a linked playlist was there at the last sync at the latest.
UPDATE songs SET library_since = COALESCE((
	SELECT MIN(CAST((julianday(json_extract(p.link, '$.LastSynced')) - 2440587.5) * 86400000 AS INTEGER))
	FROM playlist_entries e JOIN playlists p ON p.id = e.playlist_id
	WHERE e.song_id = songs.id AND json_extract(p.link, '$.LastSynced') > '1970'
), CAST(unixepoch('subsec') * 1000 AS INTEGER))
WHERE id IN (SELECT song_id FROM playlist_entries);`,
}

// Open opens the SQLite database at path and applies pending schema migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	// Pass pragmas in the DSN so every connection database/sql opens inherits them.
	options := url.Values{"_pragma": {"busy_timeout(5000)", "foreign_keys(1)", "journal_mode(WAL)"}}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: options.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db}
	if err := s.prepare(ctx, path); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) prepare(ctx context.Context, path string) error {
	var done int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&done); err != nil {
		return err
	}
	if done > 0 && done < len(migrations) {
		// Back up before migrating. Backups are never deleted automatically.
		backup := fmt.Sprintf("%s.v%d-%s", path, done, time.Now().Format("20060102-150405"))
		if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", backup); err != nil {
			return fmt.Errorf("back up: %w", err)
		}
	}
	for i := done; i < len(migrations); i++ {
		err := s.tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1))
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) tx(ctx context.Context, do func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := do(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

type scanner func(into ...any) error

func each(ctx context.Context, tx *sql.Tx, query string, args []any, row func(scanner) error) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

func texts(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	var all []string
	err := each(ctx, tx, query, args, func(scan scanner) error {
		var text string
		err := scan(&text)
		all = append(all, text)
		return err
	})
	return all, err
}
