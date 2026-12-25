package playback

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/song"
)

// deck stubs Rail, Phone, and Finder for service tests.
type deck struct {
	mu       sync.Mutex
	runs     []Run
	controls []string
	asleep   bool
	standIn  bool
	found    song.Resolution
}

func (d *deck) Play(_ context.Context, run Run) (Delivery, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.runs = append(d.runs, run)
	return d.delivery(), nil
}

func (d *deck) Control(_ context.Context, commandID string, _ Action) (Delivery, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.controls = append(d.controls, commandID)
	return d.delivery(), nil
}

func (d *deck) delivery() Delivery {
	if d.asleep {
		return Asleep
	}
	return Delivered
}

func (d *deck) Status() PhoneStatus { return PhoneStatus{Connected: !d.asleep, Simulated: d.standIn} }

func (d *deck) Resolve(context.Context, song.Request) (song.Resolution, error) { return d.found, nil }

func (d *deck) BySource(context.Context, song.Provider, string) (song.Song, error) {
	return song.Song{}, fault.NotFound
}

func (d *deck) sent() []Run {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.runs
}

func apple(id string) song.Song {
	return song.Song{ID: "song-" + id, Title: id, Sources: []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: id}}}
}

func from(p song.Provider, id string) song.Song {
	return song.Song{ID: "song-" + id, Title: id, Sources: []song.Source{{Provider: p, ExternalID: id}}}
}

func newService(d *deck) *Service {
	return New(d, map[song.Provider]Rail{song.ProviderAppleMusic: d, song.ProviderLocalFile: d}, d, ReportWait)
}

func playing(run Run, index int) Report {
	return Report{DeviceID: "phone", CommandID: run.ID, State: StatePlaying, ItemIndex: index,
		Provider: run.Items[index].Source.Provider, ExternalID: run.Items[index].Source.ExternalID, At: time.Now()}
}

func TestPlayOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		react func(*Service, Run)
		want  Outcome
	}{
		{"the phone says nothing", func(*Service, Run) {}, OutcomeSent},
		{"delivered is not playing", func(s *Service, r Run) {
			s.Answered(Answer{CommandID: r.ID, Kind: AnswerDone})
		}, OutcomeSent},
		{"playing that song", func(s *Service, r Run) { s.Reported(playing(r, 0)) }, OutcomePlaying},
		{"playing another song", func(s *Service, r Run) {
			other := playing(r, 0)
			other.ExternalID = "other"
			s.Reported(other)
		}, OutcomeSent},
		{"playing for an older command", func(s *Service, r Run) {
			old := playing(r, 0)
			old.CommandID = "cmd-old"
			s.Reported(old)
		}, OutcomeSent},
		{"held by a call", func(s *Service, r Run) {
			s.Answered(Answer{CommandID: r.ID, Kind: AnswerWaiting})
		}, OutcomeWaitingForAudio},
		{"held, then free", func(s *Service, r Run) {
			s.Answered(Answer{CommandID: r.ID, Kind: AnswerWaiting})
			time.Sleep(time.Second)
			s.Reported(playing(r, 0))
		}, OutcomePlaying},
		{"refused", func(s *Service, r Run) {
			s.Answered(Answer{CommandID: r.ID, Kind: AnswerRefused, Message: "no"})
		}, OutcomeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wanted := apple("1")
				d := &deck{found: song.Resolution{Song: &wanted}}
				s := newService(d)
				go func() {
					time.Sleep(time.Second)
					tc.react(s, d.sent()[0])
				}()
				got, err := s.PlaySong(t.Context(), song.Request{})
				if err != nil || got.Outcome != tc.want {
					t.Errorf("outcome %v (%s), want %v; err %v", got.Outcome, got.Message, tc.want, err)
				}
			})
		})
	}
}

func TestUnsureOrMissingSendsNothing(t *testing.T) {
	d := &deck{found: song.Resolution{Choices: []song.Match{{}, {}}}}
	if got, _ := newService(d).PlaySong(t.Context(), song.Request{}); got.Outcome != OutcomeNeedsChoice || len(got.Choices) != 2 {
		t.Errorf("unsure: %+v", got)
	}
	d.found = song.Resolution{OtherVersions: []string{"live"}}
	if got, _ := newService(d).PlaySong(t.Context(), song.Request{}); got.Outcome != OutcomeNotFound {
		t.Errorf("missing: %+v", got)
	}
	if len(d.runs) != 0 {
		t.Error("something was sent")
	}
}

func TestNewerRequestReleasesTheOlder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &deck{}
		s := newService(d)
		first := make(chan Response, 1)
		go func() {
			r, _ := s.PlaySongs(t.Context(), []song.Song{apple("1")}, 0)
			first <- r
		}()
		synctest.Wait()
		go func() { _, _ = s.PlaySongs(t.Context(), []song.Song{apple("2")}, 0) }()
		synctest.Wait()
		select {
		case r := <-first:
			if r.Outcome != OutcomeFailed {
				t.Errorf("outcome %v", r.Outcome)
			}
		default:
			t.Error("the older request still waits")
		}
	})
}

func TestSkippedSongs(t *testing.T) {
	upload := func(title string) song.Song { return song.Song{Title: title} }
	songs := []song.Song{upload("before"), apple("1"), upload("next"), apple("2"), upload("later")}
	for start, want := range map[int]string{1: "next later", 2: "next later", 4: "later"} {
		d := &deck{}
		got, err := newService(d).PlaySongs(t.Context(), songs, start)
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, s := range got.Skipped {
			titles = append(titles, s.Title)
		}
		if strings.Join(titles, " ") != want {
			t.Errorf("from %d: %v, want %q", start, titles, want)
		}
	}
}

func TestPlaylistGoesOutInRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var songs []song.Song
		for i := range 30 {
			songs = append(songs, apple(strconv.Itoa(i)))
		}
		songs = append(songs, from(song.ProviderSpotify, "s"), from(song.ProviderLocalFile, "f"), apple("last"))
		d := &deck{}
		s := newService(d)
		got, err := s.PlaySongs(t.Context(), songs, 2)
		if err != nil || got.Song.Title != "2" || len(got.Skipped) != 1 || got.Skipped[0].Title != "s" {
			t.Fatalf("%+v, %v", got, err)
		}
		first := d.sent()[0]
		if len(first.Items) != 25 || first.Start != 2 || first.After != "" {
			t.Fatalf("first run has %d items from %d after %q", len(first.Items), first.Start, first.After)
		}
		s.Reported(playing(first, 23))
		synctest.Wait()
		if len(d.sent()) != 1 {
			t.Fatal("sent the next run too early")
		}
		for i, size := range []int{5, 1, 1} {
			current := d.sent()[i]
			last := playing(current, len(current.Items)-1)
			s.Reported(last)
			s.Reported(last) // heartbeats repeat reports
			synctest.Wait()
			runs := d.sent()
			if len(runs) != i+2 {
				t.Fatalf("%d runs sent, want %d", len(runs), i+2)
			}
			if next := runs[i+1]; len(next.Items) != size || next.After != current.ID || next.Start != 0 {
				t.Errorf("run %d: %d items after %q", i+1, len(next.Items), next.After)
			}
		}
		if now := s.Now(t.Context()); now.Song.ID != "song-f" {
			t.Errorf("now playing %q", now.Song.ID)
		}
	})
}

func TestStopOrTakingOverEndsThePlaylist(t *testing.T) {
	for name, end := range map[string]func(context.Context, *Service){
		"stop": func(ctx context.Context, s *Service) { _, _ = s.Control(ctx, ActionStop) },
		"person took over": func(_ context.Context, s *Service) {
			s.Reported(Report{DeviceID: "phone", State: StatePlaying, ExternalID: "x", At: time.Now()})
		},
	} {
		synctest.Test(t, func(t *testing.T) {
			d := &deck{}
			s := newService(d)
			_, _ = s.PlaySongs(t.Context(), []song.Song{apple("1"), from(song.ProviderLocalFile, "f")}, 0)
			end(t.Context(), s)
			s.Reported(playing(d.sent()[0], 0))
			synctest.Wait()
			if len(d.sent()) != 1 {
				t.Errorf("%s: the next run was still sent", name)
			}
		})
	}
}

func TestLateReportDoesNotReplaceANewerOne(t *testing.T) {
	s := newService(&deck{})
	now := time.Now()
	s.Reported(Report{DeviceID: "phone", State: StatePaused, At: now})
	s.Reported(Report{DeviceID: "phone", State: StatePlaying, At: now.Add(-time.Second)})
	if got := s.Now(t.Context()).State; got != StatePaused {
		t.Errorf("state %v", got)
	}
}

func TestWhoDidItIsNotWhoSpokeLast(t *testing.T) {
	for _, standIn := range []bool{false, true} { // which one is connected now
		synctest.Test(t, func(t *testing.T) {
			d := &deck{standIn: standIn}
			s := newService(d)
			s.Reported(Report{DeviceID: "other", Simulated: !standIn, State: StatePlaying, At: time.Now()})
			go func() {
				time.Sleep(time.Second)
				d.mu.Lock()
				commandID := d.controls[0]
				d.mu.Unlock()
				s.Answered(Answer{CommandID: commandID, Kind: AnswerDone, Simulated: standIn})
			}()
			got, err := s.Control(t.Context(), ActionPause)
			if err != nil || got.Outcome != OutcomeDone || got.Simulated != standIn {
				t.Errorf("stand-in %v: %+v, %v", standIn, got, err)
			}
			if got.Now.Simulated == standIn || got.Now.Phone.Simulated != standIn {
				t.Errorf("stand-in %v: now %+v", standIn, got.Now)
			}
		})
	}
}
