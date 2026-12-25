package playlist

import (
	"slices"
	"strings"
	"time"

	"github.com/NickAwrist/music-hub/internal/song"
)

type changes struct{ added, removed, sent int }

// merge reconciles a phone library read with p using link.Agreed as the base snapshot:
//   - new library songs are inserted after their predecessor unless claimed by a pending entry;
//   - deleted library songs are removed on complete reads only;
//   - library reorders replace hub order on complete reads only.
func merge(p *Playlist, c Contents, newEntry func(song.LibrarySong) (Entry, error)) (changes, error) {
	var did changes
	link := p.Link
	before := link.Agreed
	kept, isNew := pair(before, c.Songs, func(a Agreed) bool { return p.index(a.EntryID) >= 0 })

	after := make([]Agreed, len(c.Songs))
	for j, s := range c.Songs {
		after[j].Song = s
	}
	last := -1
	reordered := false
	for i, j := range kept {
		if j < 0 {
			continue
		}
		if p.index(before[i].EntryID) >= 0 {
			after[j].EntryID = before[i].EntryID
		}
		reordered = reordered || j < last
		last = j
	}

	// Pending entries claim unmatched library songs (newly added or previously removed on the hub only).
	for i := range p.Entries {
		e := &p.Entries[i]
		if e.State != EntryPending {
			continue
		}
		for j := range after {
			if after[j].EntryID == "" && same(library(e.Song, link.Provider), after[j].Song) {
				after[j].EntryID = e.ID
				isNew[j] = false
				e.State, e.Note = EntrySynced, ""
				break
			}
		}
	}

	if p.Sending != nil {
		claimSent(p, after, isNew)
	}

	place := 0
	for j := range after {
		if isNew[j] {
			e, err := newEntry(after[j].Song)
			if err != nil {
				return changes{}, err
			}
			p.Entries = slices.Insert(p.Entries, place, e)
			after[j].EntryID = e.ID
			did.added++
		}
		if i := p.index(after[j].EntryID); i >= 0 {
			place = i + 1
		}
	}

	if c.Complete {
		for i, j := range kept {
			if at := p.index(before[i].EntryID); j < 0 && at >= 0 {
				p.Entries = slices.Delete(p.Entries, at, at+1)
				did.removed++
			}
		}
		if reordered {
			takeOrder(p, after)
		}
	} else {
		after = keepUnseen(before, after, kept)
	}
	link.Agreed = after
	if c.Playlist.Name != "" {
		link.ExternalName = c.Playlist.Name
	}
	link.LastSynced = time.Now()
	return did, nil
}

// claimSent reconciles leftover entries from an in-flight add. Entries deleted on the hub
// since dispatch are not re-imported; if Apple re-mapped IDs/titles, match remaining counts 1:1 when title or artist matches.
func claimSent(p *Playlist, after []Agreed, isNew []bool) {
	var missing []Agreed
	for _, sent := range p.Sending.Songs {
		if i := p.index(sent.EntryID); i >= 0 {
			if p.Entries[i].State == EntryPending {
				missing = append(missing, sent)
			}
			continue
		}
		for j := range after {
			if isNew[j] && same(sent.Song, after[j].Song) {
				isNew[j] = false
				break
			}
		}
	}
	var fresh []int
	for j := range after {
		if isNew[j] {
			fresh = append(fresh, j)
		}
	}
	if len(fresh) != len(missing) {
		return
	}
	for n, j := range fresh {
		if a, b := missing[n].Song, after[j].Song; !strings.EqualFold(a.Title, b.Title) && !strings.EqualFold(a.Artist, b.Artist) {
			return
		}
	}
	for n, j := range fresh {
		e := &p.Entries[p.index(missing[n].EntryID)]
		after[j].EntryID, isNew[j] = e.ID, false
		e.State, e.Note = EntrySynced, ""
	}
}

// keepUnseen preserves unshown entries from before during a partial read, inserting new songs after their predecessor.
func keepUnseen(before, after []Agreed, kept []int) []Agreed {
	out := slices.Clone(before)
	at := slices.Clone(kept) // Read index for each entry in out, or -1.
	for i, j := range kept {
		if j >= 0 {
			out[i] = after[j]
		}
	}
	for j := range after {
		if !slices.Contains(at, j) {
			i := 0
			if j > 0 {
				i = slices.Index(at, j-1) + 1
			}
			out, at = slices.Insert(out, i, after[j]), slices.Insert(at, i, j)
		}
	}
	return out
}

// takeOrder reorders synced entries to match order while keeping unsynced entries in place.
func takeOrder(p *Playlist, order []Agreed) {
	var sorted []Entry
	for _, a := range order {
		if i := p.index(a.EntryID); i >= 0 {
			sorted = append(sorted, p.Entries[i])
		}
	}
	for i, e := range p.Entries {
		if slices.ContainsFunc(sorted, func(s Entry) bool { return s.ID == e.ID }) {
			continue
		}
		sorted = slices.Insert(sorted, min(i, len(sorted)), e)
	}
	p.Entries = sorted
}

// pair matches agreed entries against fresh by ID first, then by recording metadata.
// Returns new indices (-1 if missing) and a new-song mask. For duplicate songs, live hub
// entries are matched before hub-deleted copies.
func pair(agreed []Agreed, fresh []song.LibrarySong, live func(Agreed) bool) (positions []int, isNew []bool) {
	positions, isNew = make([]int, len(agreed)), make([]bool, len(fresh))
	for i := range positions {
		positions[i] = -1
	}
	for j := range isNew {
		isNew[j] = true
	}
	for _, match := range []func(a, b song.LibrarySong) bool{sameID, same} {
		for i, a := range agreed {
			if positions[i] >= 0 {
				continue
			}
			for j, f := range fresh {
				if isNew[j] && match(a.Song, f) {
					positions[i], isNew[j] = j, false
					break
				}
			}
		}
	}
	for i, a := range agreed {
		if positions[i] >= 0 || !live(a) {
			continue
		}
		for k, b := range agreed {
			if positions[k] >= 0 && !live(b) && same(a.Song, b.Song) {
				positions[i], positions[k] = positions[k], -1
				break
			}
		}
	}
	return positions, isNew
}

func sameID(a, b song.LibrarySong) bool { return a.ExternalID != "" && a.ExternalID == b.ExternalID }

func same(a, b song.LibrarySong) bool {
	if a.ExternalID == "" && b.ExternalID == "" {
		return a.SameUpload(b)
	}
	return sameID(a, b) || song.SameRecording(a.Song(song.ProviderUnspecified), b.Song(song.ProviderUnspecified))
}

func library(s song.Song, p song.Provider) song.LibrarySong {
	return song.LibrarySong{ExternalID: s.ExternalID(p), Title: s.Title, Artist: s.Artist, Album: s.Album, Duration: s.Duration}
}
