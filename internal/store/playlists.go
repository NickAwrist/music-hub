package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/song"
)

// Playlists reads all playlists and their entries in a single transaction for a consistent snapshot.
func (s *Store) Playlists(ctx context.Context) (all []playlist.Playlist, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		all, err = playlists(ctx, tx, "")
		return err
	})
	return all, err
}

func playlists(ctx context.Context, tx *sql.Tx, playlistID string) ([]playlist.Playlist, error) {
	shown, err := songs(ctx, tx, `
		FROM songs WHERE id IN (
			SELECT song_id FROM playlist_entries WHERE ?1 IN ('', playlist_id)
			UNION SELECT cover_song FROM playlists WHERE ?1 IN ('', id))`, playlistID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]song.Song, len(shown))
	for _, item := range shown {
		byID[item.ID] = item
	}
	entries := map[string][]playlist.Entry{}
	err = each(ctx, tx, `
		SELECT playlist_id, id, state, note, song_id FROM playlist_entries WHERE ?1 IN ('', playlist_id)
		ORDER BY playlist_id, position`, []any{playlistID},
		func(scan scanner) error {
			var in, songID string
			var e playlist.Entry
			if err := scan(&in, &e.ID, &e.State, &e.Note, &songID); err != nil {
				return err
			}
			e.Song = byID[songID]
			entries[in] = append(entries[in], e)
			return nil
		})
	if err != nil {
		return nil, err
	}
	var all []playlist.Playlist
	err = each(ctx, tx, `
		SELECT id, name, revision, link, sending, cover_image, cover_song FROM playlists WHERE ?1 IN ('', id)
		ORDER BY name COLLATE NOCASE, id`, []any{playlistID},
		func(scan scanner) error {
			var p playlist.Playlist
			var link, sending, coverSong sql.NullString
			var coverImage string
			if err := scan(&p.ID, &p.Name, &p.Revision, &link, &sending, &coverImage, &coverSong); err != nil {
				return err
			}
			if link.Valid {
				if err := json.Unmarshal([]byte(link.String), &p.Link); err != nil {
					return err
				}
			}
			if sending.Valid {
				if err := json.Unmarshal([]byte(sending.String), &p.Sending); err != nil {
					return err
				}
			}
			switch {
			case coverSong.Valid:
				item := byID[coverSong.String]
				p.Cover = &playlist.Cover{Song: &item}
			case coverImage != "":
				p.Cover = &playlist.Cover{Image: coverImage}
			}
			p.Entries = entries[p.ID]
			all = append(all, p)
			return nil
		})
	return all, err
}

func (s *Store) SavePlaylist(ctx context.Context, p playlist.Playlist) (saved playlist.Playlist, err error) {
	link, err := encoded(p.Link)
	if err != nil {
		return saved, err
	}
	sending, err := encoded(p.Sending)
	if err != nil {
		return saved, err
	}
	var coverImage string
	var coverSong sql.NullString
	if p.Cover != nil {
		coverImage = p.Cover.Image
		if p.Cover.Song != nil {
			coverSong = sql.NullString{String: p.Cover.Song.ID, Valid: true}
		}
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO playlists (id, name, revision, link, sending, cover_image, cover_song) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name, link = excluded.link, sending = excluded.sending,
				cover_image = excluded.cover_image, cover_song = excluded.cover_song,
				-- a change to one of its songs may have moved it on in the meantime
				revision = MAX(excluded.revision, revision + 1)`,
			p.ID, p.Name, p.Revision, link, sending, coverImage, coverSong)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM playlist_entries WHERE playlist_id = ?`, p.ID); err != nil {
			return err
		}
		now := time.Now()
		arrivals := make([]library.Arrival, len(p.Entries))
		for i, e := range p.Entries {
			_, err := tx.ExecContext(ctx, `
				INSERT INTO playlist_entries (id, playlist_id, position, song_id, state, note) VALUES (?, ?, ?, ?, ?, ?)`,
				e.ID, p.ID, i, e.Song.ID, e.State, e.Note)
			if err != nil {
				return err
			}
			arrivals[i] = library.Arrival{SongID: e.Song.ID, At: now}
		}
		if _, err := addToLibrary(ctx, tx, arrivals); err != nil {
			return err
		}
		all, err := playlists(ctx, tx, p.ID)
		if err == nil {
			saved = all[0]
		}
		return err
	})
	return saved, err
}

func encoded[T any](value *T) (sql.NullString, error) {
	if value == nil {
		return sql.NullString{}, nil
	}
	raw, err := json.Marshal(value)
	return sql.NullString{String: string(raw), Valid: err == nil}, err
}

func (s *Store) DeletePlaylist(ctx context.Context, playlistID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM playlists WHERE id = ?`, playlistID)
	return err
}
