package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	"modernc.org/sqlite"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/id"
	"github.com/NickAwrist/music-hub/internal/song"
)

var errNoSong = fault.New(fault.NotFound, "store.song", "There is no such song.")

func init() {
	// Register fold for query-time sorting and filtering; no schema object depends on it so external SQLite tools can open hub.db.
	sqlite.MustRegisterDeterministicScalarFunction("fold", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, _ := args[0].(string)
		return song.Fold(text), nil
	})
}

// songs queries songs and their sources using a SQL suffix starting with FROM.
func songs(ctx context.Context, tx *sql.Tx, from string, args ...any) ([]song.Song, error) {
	var all []song.Song
	at := map[string]int{}
	err := each(ctx, tx, `
		SELECT id, title, artist, album, duration_ms, release_year, version, library_since, cover `+from, args,
		func(scan scanner) error {
			var item song.Song
			var milliseconds int64
			var since sql.NullInt64
			if err := scan(&item.ID, &item.Title, &item.Artist, &item.Album, &milliseconds, &item.ReleaseYear, &item.Version, &since, &item.Cover); err != nil {
				return err
			}
			item.Duration = time.Duration(milliseconds) * time.Millisecond
			if since.Valid {
				item.LibrarySince = time.UnixMilli(since.Int64)
			}
			at[item.ID] = len(all)
			all = append(all, item)
			return nil
		})
	if err != nil || len(all) == 0 {
		return nil, err
	}
	// Fetch sources by collected song IDs to avoid re-evaluating the library filter/sort query.
	list, err := json.Marshal(slices.Collect(maps.Keys(at)))
	if err != nil {
		return nil, err
	}
	err = each(ctx, tx, `
		SELECT song_id, provider, external_id, album, artwork_url FROM song_sources
		WHERE song_id IN (SELECT value FROM json_each(?)) ORDER BY song_id, position`, []any{string(list)},
		func(scan scanner) error {
			var songID string
			var source song.Source
			if err := scan(&songID, &source.Provider, &source.ExternalID, &source.Album, &source.ArtworkURL); err != nil {
				return err
			}
			item := &all[at[songID]]
			item.Sources = append(item.Sources, source)
			return nil
		})
	return all, err
}

func oneSong(ctx context.Context, tx *sql.Tx, from string, args ...any) (song.Song, error) {
	found, err := songs(ctx, tx, from, args...)
	if err != nil {
		return song.Song{}, err
	}
	if len(found) == 0 {
		return song.Song{}, errNoSong
	}
	return found[0], nil
}

func songByID(ctx context.Context, tx *sql.Tx, songID string) (song.Song, error) {
	return oneSong(ctx, tx, `FROM songs WHERE id = ?`, songID)
}

func songBySource(ctx context.Context, tx *sql.Tx, p song.Provider, externalID string) (song.Song, error) {
	return oneSong(ctx, tx, `
		FROM songs WHERE id = (SELECT song_id FROM song_sources WHERE provider = ? AND external_id = ?)`, p, externalID)
}

func (s *Store) Song(ctx context.Context, songID string) (item song.Song, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		item, err = songByID(ctx, tx, songID)
		return err
	})
	return item, err
}

func (s *Store) SongBySource(ctx context.Context, p song.Provider, externalID string) (item song.Song, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		item, err = songBySource(ctx, tx, p, externalID)
		return err
	})
	return item, err
}

// SaveSong upserts item, preserving the existing hub ID and library metadata when its first source is already stored.
func (s *Store) SaveSong(ctx context.Context, item song.Song) (saved song.Song, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		saved, err = saveSong(ctx, tx, item)
		return err
	})
	return saved, err
}

func saveSong(ctx context.Context, tx *sql.Tx, item song.Song) (song.Song, error) {
	item.ID = id.New("song")
	if len(item.Sources) > 0 {
		known, err := songBySource(ctx, tx, item.Sources[0].Provider, item.Sources[0].ExternalID)
		switch {
		case err == nil:
			// Preserve hub-owned fields across catalog metadata refreshes.
			item.ID, item.LibrarySince = known.ID, known.LibrarySince
			if item.ArtworkURL() == "" {
				item.Cover = known.Cover
			}
			if reflect.DeepEqual(item, known) {
				return known, nil
			}
		case !errors.Is(err, fault.NotFound):
			return song.Song{}, err
		}
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO songs (id, title, artist, album, duration_ms, release_year, version, cover)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET title = excluded.title, artist = excluded.artist, album = excluded.album,
			duration_ms = excluded.duration_ms, release_year = excluded.release_year, version = excluded.version, cover = excluded.cover`,
		item.ID, item.Title, item.Artist, item.Album, item.Duration.Milliseconds(), item.ReleaseYear, item.Version, item.Cover)
	if err != nil {
		return song.Song{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM song_sources WHERE song_id = ?`, item.ID); err != nil {
		return song.Song{}, err
	}
	for i, source := range item.Sources {
		if err := saveSource(ctx, tx, item.ID, i, source); err != nil {
			return song.Song{}, err
		}
	}
	return item, changed(ctx, tx, item.ID)
}

func saveSource(ctx context.Context, tx *sql.Tx, songID string, position int, source song.Source) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO song_sources (song_id, position, provider, external_id, album, artwork_url, detailed)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		songID, position, source.Provider, source.ExternalID, source.Album, source.ArtworkURL, source.ArtworkURL != "")
	return err
}

func (s *Store) Recognize(ctx context.Context, p song.Provider, unknown []song.LibrarySong) (all []song.Song, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		all, err = recognizeAll(ctx, tx, p, unknown)
		return err
	})
	return all, err
}

func recognizeAll(ctx context.Context, tx *sql.Tx, p song.Provider, unknown []song.LibrarySong) ([]song.Song, error) {
	all := make([]song.Song, len(unknown))
	for i, l := range unknown {
		item, err := recognize(ctx, tx, p, l)
		switch {
		case errors.Is(err, fault.NotFound):
			item, err = saveSong(ctx, tx, l.Song(p))
		case err == nil && l.ExternalID != "" && item.ExternalID(p) == "":
			source := l.Song(p).Sources[0]
			if err = saveSource(ctx, tx, item.ID, len(item.Sources), source); err == nil {
				item.Sources = append(item.Sources, source)
				err = changed(ctx, tx, item.ID)
			}
		}
		if err != nil {
			return nil, err
		}
		if l.LibraryID != "" {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO library_ids (provider, library_id, song_id) VALUES (?, ?, ?)
				ON CONFLICT DO UPDATE SET song_id = excluded.song_id`, p, l.LibraryID, item.ID); err != nil {
				return nil, err
			}
		}
		all[i] = item
	}
	return all, nil
}

func recognize(ctx context.Context, tx *sql.Tx, p song.Provider, l song.LibrarySong) (song.Song, error) {
	if l.ExternalID != "" {
		if item, err := songBySource(ctx, tx, p, l.ExternalID); !errors.Is(err, fault.NotFound) {
			return item, err
		}
	}
	if l.LibraryID != "" {
		item, err := oneSong(ctx, tx, `
			FROM songs WHERE id = (SELECT song_id FROM library_ids WHERE provider = ? AND library_id = ?)`, p, l.LibraryID)
		if !errors.Is(err, fault.NotFound) {
			return item, err
		}
	}
	if l.ExternalID != "" {
		return song.Song{}, errNoSong
	}
	// Exclude uploads already bound to a different library_id for this provider.
	alike, err := songs(ctx, tx, `
		FROM songs WHERE title = ? AND NOT EXISTS (SELECT 1 FROM song_sources WHERE song_id = songs.id)
			AND (? = '' OR NOT EXISTS (SELECT 1 FROM library_ids WHERE song_id = songs.id AND provider = ?))
		ORDER BY rowid`, l.Title, l.LibraryID, p)
	if err != nil {
		return song.Song{}, err
	}
	for _, item := range alike {
		if l.SameUpload(song.LibrarySong{Title: item.Title, Artist: item.Artist, Album: item.Album, Duration: item.Duration}) {
			return item, nil
		}
	}
	return song.Song{}, errNoSong
}

func (s *Store) Undetailed(ctx context.Context, p song.Provider, limit int) ([]string, error) {
	var ids []string
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		ids, err = texts(ctx, tx, `SELECT external_id FROM song_sources WHERE provider = ? AND NOT detailed ORDER BY rowid LIMIT ?`, p, limit)
		return err
	})
	return ids, err
}

// SaveDetails updates artist, release year, and artwork, and fills in a missing album.
// Title, duration, and version stay unchanged.
func (s *Store) SaveDetails(ctx context.Context, p song.Provider, externalIDs []string, found []song.Song) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var completed []string
		for _, item := range found {
			for _, source := range item.Sources {
				if source.Provider != p {
					continue
				}
				var songID string
				err := tx.QueryRowContext(ctx, `
					UPDATE song_sources SET artwork_url = ?, album = CASE album WHEN '' THEN ? ELSE album END
					WHERE provider = ? AND external_id = ? RETURNING song_id`,
					source.ArtworkURL, source.Album, p, source.ExternalID).Scan(&songID)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `
					UPDATE songs SET artist = ?, album = CASE album WHEN '' THEN ? ELSE album END, release_year = ?,
						cover = CASE ? WHEN '' THEN cover ELSE '' END WHERE id = ?`,
					item.Artist, item.Album, item.ReleaseYear, source.ArtworkURL, songID); err != nil {
					return err
				}
				completed = append(completed, songID)
			}
		}
		for _, externalID := range externalIDs {
			if _, err := tx.ExecContext(ctx, `UPDATE song_sources SET detailed = 1 WHERE provider = ? AND external_id = ?`, p, externalID); err != nil {
				return err
			}
		}
		return changed(ctx, tx, completed...)
	})
}

// changed bumps revisions on affected playlists (entries or cover_song) and the library.
func changed(ctx context.Context, tx *sql.Tx, songIDs ...string) error {
	list, err := json.Marshal(songIDs)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE playlists SET revision = revision + 1
		WHERE cover_song IN (SELECT value FROM json_each(?1))
			OR id IN (SELECT playlist_id FROM playlist_entries WHERE song_id IN (SELECT value FROM json_each(?1)))`, string(list)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE library SET revision = revision + 1
		WHERE EXISTS (SELECT 1 FROM songs WHERE library_since IS NOT NULL AND id IN (SELECT value FROM json_each(?)))`, string(list))
	return err
}
