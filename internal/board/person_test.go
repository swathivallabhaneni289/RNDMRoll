package board

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/swathivallabhaneni289/RNDMRoll/internal/spin"
)

func TestPersonCursorRoundTripAndRefusals(t *testing.T) {
	for _, d := range []string{"2026-10-08", "2028-02-29"} {
		got, err := DecodePersonCursor(EncodePersonCursor(d))
		if err != nil || got != d {
			t.Fatalf("round trip %s: %q %v", d, got, err)
		}
	}
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, bad := range []string{
		// Empty, not base64, and the old cursor (an entry id).
		"", "nope", "0d3f1c2e-8a4b-4c6d-9e0f-1a2b3c4d5e6f",
		// The diary's cursor is not this list's.
		b64("v1:2026-10-08"),
		// Not a real date, a short one, padded base64, too long.
		b64("person1:2026-13-01"), b64("person1:2026-02-30"), b64("person1:2026-10-0"),
		base64.URLEncoding.EncodeToString([]byte("person1:2026-10-0")), strings.Repeat("a", 200),
	} {
		if _, err := DecodePersonCursor(bad); !errors.Is(err, ErrBadCursor) {
			t.Errorf("cursor %q: %v, want ErrBadCursor", bad, err)
		}
	}
}

// gridRepo is a Repository whose PersonEntries hands back the rows that
// match and keeps what it was asked; PersonPosts reads nothing else.
type gridRepo struct {
	Repository
	rows      []EntryRow
	before    *string
	limit     int
	dayInPlay *string
}

func (r *gridRepo) PersonEntries(_ context.Context, _, _ uuid.UUID, dayInPlay, before *string, limit int) ([]EntryRow, error) {
	r.before, r.limit, r.dayInPlay = before, limit, dayInPlay
	out := []EntryRow{}
	for _, e := range r.rows {
		if (before == nil || e.LocalDate < *before) && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

// TestPersonPostsCursorIsTheLastTilesDate: the next page starts from a date,
// never from an entry, so it needs nothing of the page before to still exist.
func TestPersonPostsCursorIsTheLastTilesDate(t *testing.T) {
	repo := &gridRepo{rows: []EntryRow{
		{ID: uuid.New(), LocalDate: "2026-10-08"},
		{ID: uuid.New(), LocalDate: "2026-10-07"},
		{ID: uuid.New(), LocalDate: "2026-10-06"},
	}}
	// 7 PM in UTC on October 9: before 8 PM, so the day in play is the 8th.
	s := NewService(repo, nil, clockFacts{now: time.Date(2026, 10, 9, 19, 0, 0, 0, time.UTC), zone: time.UTC}, nil, nil)
	viewer, owner := uuid.New(), uuid.New()

	posts, next, err := s.PersonPosts(context.Background(), viewer, owner, nil, 2)
	if err != nil || len(posts) != 2 || posts[1].LocalDate != "2026-10-07" || next == nil || *next != "2026-10-07" {
		t.Fatalf("page 1: %+v next %v err %v", posts, next, err)
	}
	if repo.dayInPlay == nil || *repo.dayInPlay != "2026-10-08" {
		t.Fatalf("page 1 asked with the day in play %v, want 2026-10-08 (before 8 PM it is last night)", repo.dayInPlay)
	}
	if repo.before != nil || repo.limit != 3 {
		t.Fatalf("page 1 asked before %v limit %d, want nil and one more than the page", repo.before, repo.limit)
	}

	// The tile the cursor came from is gone: the date still places the page.
	repo.rows = append(repo.rows[:1], repo.rows[2:]...)
	posts, next, err = s.PersonPosts(context.Background(), viewer, owner, next, 2)
	if err != nil || len(posts) != 1 || posts[0].LocalDate != "2026-10-06" || next != nil {
		t.Fatalf("page 2: %+v next %v err %v", posts, next, err)
	}
	if repo.before == nil || *repo.before != "2026-10-07" {
		t.Fatalf("page 2 asked before %v, want 2026-10-07", repo.before)
	}
}

// clockFacts is Facts with a fixed now and the viewer's zone (ViewerClock),
// or no zone at all (missing), and the owner's zone (ZoneOf): ownerZone, the
// viewer's zone when that is nil, or none at all (ownerMissing). The person
// page reads nothing else of it.
type clockFacts struct {
	Facts
	now          time.Time
	zone         *time.Location
	missing      bool
	ownerZone    *time.Location
	ownerMissing bool
}

func (f clockFacts) ViewerClock(context.Context, string) (time.Time, *time.Location, error) {
	if f.missing {
		return time.Time{}, nil, spin.ErrZoneMissing
	}
	return f.now, f.zone, nil
}

func (f clockFacts) ZoneOf(context.Context, string) (*time.Location, string, error) {
	z := f.ownerZone
	if z == nil {
		z = f.zone
	}
	if f.ownerMissing || z == nil {
		return nil, "", spin.ErrZoneMissing
	}
	return z, z.String(), nil
}

// countRepo is a Repository whose PostCount keeps the day in play it was
// asked with.
type countRepo struct {
	Repository
	dayInPlay *string
	asked     bool
}

func (r *countRepo) PostCount(_ context.Context, _, _ uuid.UUID, dayInPlay *string) (int, error) {
	r.dayInPlay, r.asked = dayInPlay, true
	return 3, nil
}

// TestPersonPageDayInPlay: the grid and the Posts figure are read with the
// same cut-off, the earlier of the viewer's day in play and the owner's (the
// plain 8 PM rule, at the viewer's now, each in their own stored zone), and
// with none at all while either has no readable zone, so then only the days
// the viewer posted are open (the old, strict rule), never an error.
func TestPersonPageDayInPlay(t *testing.T) {
	ctx := context.Background()
	viewer, owner := uuid.New(), uuid.New()
	ny := loadZone(t, "America/New_York")
	kolkata := loadZone(t, "Asia/Kolkata")
	kiritimati := loadZone(t, "Pacific/Kiritimati")
	// 06:30 UTC on November 28: noon in Kolkata, 8:30 PM in Kiritimati.
	noonIST := time.Date(2026, 11, 28, 6, 30, 0, 0, time.UTC)
	cases := []struct {
		name  string
		facts clockFacts
		want  string
	}{
		// 8:30 PM in New York on October 8: the 8th is in play.
		{"after 8 PM", clockFacts{now: time.Date(2026, 10, 9, 0, 30, 0, 0, time.UTC), zone: ny}, "2026-10-08"},
		// 7:59 PM there: still the 7th, last night.
		{"before 8 PM", clockFacts{now: time.Date(2026, 10, 8, 23, 59, 0, 0, time.UTC), zone: ny}, "2026-10-07"},
		// 1 AM on the 9th: still the 8th.
		{"after midnight", clockFacts{now: time.Date(2026, 10, 9, 5, 0, 0, 0, time.UTC), zone: ny}, "2026-10-08"},
		{"no zone yet", clockFacts{missing: true}, ""},
		{"the owner has no zone", clockFacts{now: noonIST, zone: kolkata, ownerMissing: true}, ""},
		// A viewer who stores a zone further east does not move a Kolkata
		// friend's cut-off: Nov 27 is still in play for the friend.
		{"the viewer moved east", clockFacts{now: noonIST, zone: kiritimati, ownerZone: kolkata}, "2026-11-27"},
		// A friend further east does not move the viewer's either.
		{"the owner is east", clockFacts{now: noonIST, zone: kolkata, ownerZone: kiritimati}, "2026-11-27"},
		{"both east", clockFacts{now: noonIST, zone: kiritimati, ownerZone: kiritimati}, "2026-11-28"},
	}
	for _, c := range cases {
		grid := &gridRepo{}
		if _, _, err := NewService(grid, nil, c.facts, nil, nil).PersonPosts(ctx, viewer, owner, nil, 1); err != nil {
			t.Fatalf("%s: the grid: %v", c.name, err)
		}
		count := &countRepo{}
		n, err := NewService(count, nil, c.facts, nil, nil).PersonPostCount(ctx, viewer, owner)
		if err != nil || n != 3 || !count.asked {
			t.Fatalf("%s: the figure: %d %v", c.name, n, err)
		}
		for what, got := range map[string]*string{"grid": grid.dayInPlay, "figure": count.dayInPlay} {
			if c.want == "" {
				if got != nil {
					t.Errorf("%s: the %s asked with %s, want none", c.name, what, *got)
				}
			} else if got == nil || *got != c.want {
				t.Errorf("%s: the %s asked with %v, want %s", c.name, what, got, c.want)
			}
		}
	}
}

// TestBeforeDayInPlay: only a date strictly before the day in play is open
// without the viewer's post; no day in play, or one that does not read,
// opens nothing.
func TestBeforeDayInPlay(t *testing.T) {
	dip := "2026-10-08"
	bad := "nope"
	for _, c := range []struct {
		date string
		dip  *string
		want bool
	}{
		{"2026-10-07", &dip, true},
		{"2025-12-31", &dip, true},
		{"2026-10-08", &dip, false},
		{"2026-10-09", &dip, false},
		{"2026-10-07", nil, false},
		{"2026-10-07", &bad, false},
		{"bad", &dip, false},
	} {
		if got := beforeDayInPlay(c.date, c.dip); got != c.want {
			t.Errorf("%s before %v: %v, want %v", c.date, c.dip, got, c.want)
		}
	}
}

func loadZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// TestOpenBeforeAt: the cut-off is the earlier of the two days in play, so
// no zone the viewer stores opens a friend's day in play early, and it is
// none when either zone is missing.
func TestOpenBeforeAt(t *testing.T) {
	kolkata := loadZone(t, "Asia/Kolkata")
	kiritimati := loadZone(t, "Pacific/Kiritimati")
	gmtMinus14 := loadZone(t, "Etc/GMT-14")
	la := loadZone(t, "America/Los_Angeles")
	noonIST := time.Date(2026, 11, 28, 6, 30, 0, 0, time.UTC)
	for _, c := range []struct {
		name          string
		now           time.Time
		viewer, owner *time.Location
		want          string
	}{
		{"same zone, before 8 PM", noonIST, kolkata, kolkata, "2026-11-27"},
		{"the viewer moved to Kiritimati", noonIST, kiritimati, kolkata, "2026-11-27"},
		{"the viewer moved to Etc/GMT-14", noonIST, gmtMinus14, kolkata, "2026-11-27"},
		// 10 PM in LA on Nov 27 is 8 PM on Nov 28 in Kiritimati: Nov 27 is
		// still in play for the LA friend, so it waits.
		{"a friend in LA after their 8 PM", time.Date(2026, 11, 28, 6, 0, 0, 0, time.UTC), kiritimati, la, "2026-11-27"},
		// 9 PM in Kolkata on Nov 28 is 7:30 AM in LA: the LA friend's Nov 27
		// waits for their own 8 PM, even for a Kolkata viewer.
		{"a viewer east of the friend", time.Date(2026, 11, 28, 15, 30, 0, 0, time.UTC), kolkata, la, "2026-11-27"},
		{"same zone, after 8 PM", time.Date(2026, 11, 28, 15, 30, 0, 0, time.UTC), kolkata, kolkata, "2026-11-28"},
	} {
		got := openBeforeAt(c.now, c.viewer, c.owner)
		if got == nil || *got != c.want {
			t.Errorf("%s: %v, want %s", c.name, got, c.want)
		}
	}
	if got := openBeforeAt(noonIST, nil, kolkata); got != nil {
		t.Errorf("no viewer zone: %s, want none", *got)
	}
	if got := openBeforeAt(noonIST, kolkata, nil); got != nil {
		t.Errorf("no owner zone: %s, want none", *got)
	}
}
