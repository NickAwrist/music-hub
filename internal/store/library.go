package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/song"
)

var orders = map[library.Sort]string{
	library.SortUnspecified: "library_since DESC, rowid",
	library.SortRecent:      "library_since DESC, rowid",
	library.SortTitle:       "fold(title), fold(artist), rowid",
	library.SortArtist:      "fold(artist), fold(album), fold(title), rowid",
}

func (s *Store) Library(ctx context.Context, v library.View, offset, limit int) (library.Page, error) {
	order, known := orders[v.Sort]
	if !known {
		return library.Page{}, fault.New(fault.InvalidRequest, "store.library", "The library can't be sorted that way.")
	}
	from := "FROM songs WHERE library_since IS NOT NULL"
	var args []any
	words := strings.Fields(song.Fold(v.Text))
	for _, word := range words {
		from += " AND instr(fold(title || ' ' || artist || ' ' || album), ?)"
		args = append(args, word)
	}
	if symbols := strings.TrimSpace(v.Text); len(words) == 0 && symbols != "" {
		from += " AND instr(title || ' ' || artist || ' ' || album, ?)"
		args = append(args, symbols)
	}
	if limit == 0 {
		limit = -1 // SQLite interprets LIMIT -1 as unbounded.
	}
	var page library.Page
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		if err := tx.QueryRowContext(ctx, "SELECT (SELECT revision FROM library), count(*) "+from, args...).Scan(&page.Revision, &page.Total); err != nil {
			return err
		}
		page.Songs, err = songs(ctx, tx, from+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(args, limit, offset)...)
		return err
	})
	return page, err
}

func (s *Store) AddToLibrary(ctx context.Context, arrivals []library.Arrival) (all []library.Kept, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		all, err = addToLibrary(ctx, tx, arrivals)
		return err
	})
	return all, err
}

func (s *Store) ImportSongs(ctx context.Context, p song.Provider, songs []song.LibrarySong) (all []library.Kept, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		known, err := recognizeAll(ctx, tx, p, songs)
		if err != nil {
			return err
		}
		arrivals := make([]library.Arrival, len(songs))
		for i, l := range songs {
			arrivals[i] = library.Arrival{SongID: known[i].ID, At: l.AddedAt}
		}
		all, err = addToLibrary(ctx, tx, arrivals)
		return err
	})
	return all, err
}

// addToLibrary sets library_since on songs not already in the library and bumps the library revision if any were added.
func addToLibrary(ctx context.Context, tx *sql.Tx, arrivals []library.Arrival) ([]library.Kept, error) {
	all := make([]library.Kept, len(arrivals))
	added := false
	for i, a := range arrivals {
		result, err := tx.ExecContext(ctx, `UPDATE songs SET library_since = ? WHERE id = ? AND library_since IS NULL`, a.At.UnixMilli(), a.SongID)
		if err != nil {
			return nil, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		all[i].New = n > 0
		added = added || all[i].New
		if all[i].Song, err = songByID(ctx, tx, a.SongID); err != nil {
			return nil, err
		}
	}
	if !added {
		return all, nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE library SET revision = revision + 1`)
	return all, err
}

func (s *Store) RemoveFromLibrary(ctx context.Context, songID string) (in []library.Playlist, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if in, err = playlistsWith(ctx, tx, songID); err != nil || len(in) > 0 {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE songs SET library_since = NULL WHERE id = ? AND library_since IS NOT NULL`, songID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fault.New(fault.NotFound, "store.library", "That song isn't in the library.")
		}
		_, err = tx.ExecContext(ctx, `UPDATE library SET revision = revision + 1`)
		return err
	})
	return in, err
}

func (s *Store) PlaylistsWith(ctx context.Context, songID string) (in []library.Playlist, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		in, err = playlistsWith(ctx, tx, songID)
		return err
	})
	return in, err
}

func playlistsWith(ctx context.Context, tx *sql.Tx, songID string) ([]library.Playlist, error) {
	var in []library.Playlist
	err := each(ctx, tx, `
		SELECT id, name FROM playlists WHERE id IN (SELECT playlist_id FROM playlist_entries WHERE song_id = ?)
		ORDER BY name COLLATE NOCASE, id`, []any{songID},
		func(scan scanner) error {
			var p library.Playlist
			err := scan(&p.ID, &p.Name)
			in = append(in, p)
			return err
		})
	return in, err
}

func (s *Store) SetSongCover(ctx context.Context, songID, image string) (item song.Song, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if item, err = songByID(ctx, tx, songID); err != nil {
			return err
		}
		if item.Cover != "" || item.ArtworkURL() != "" {
			return fault.New(fault.AlreadyExists, "store.cover", "%s has a cover already.", item.Title)
		}
		item.Cover = image
		if _, err := tx.ExecContext(ctx, `UPDATE songs SET cover = ? WHERE id = ?`, image, songID); err != nil {
			return err
		}
		return changed(ctx, tx, songID)
	})
	return item, err
}

// CoversInUse returns all cover filenames referenced by songs or playlists.
func (s *Store) CoversInUse(ctx context.Context) (names []string, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		names, err = texts(ctx, tx, `SELECT cover FROM songs WHERE cover <> '' UNION SELECT cover_image FROM playlists WHERE cover_image <> ''`)
		return err
	})
	return names, err
}
