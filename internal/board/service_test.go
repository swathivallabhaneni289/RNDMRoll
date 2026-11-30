package board

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/swathivallabhaneni289/RNDMRoll/internal/social"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/spin"
)

// dayRepo is a Repository for the Board: it holds visible rows on several
// dates (the day in play and earlier ones the viewer posted) and keeps the
// dates each read was asked for. Board reads nothing else.
type dayRepo struct {
	Repository
	rows        []EntryRow
	posted      int
	names       []string
	cardsAsked  [][]string
	lockedAsked []string
}

func (r *dayRepo) Cards(_ context.Context, _ uuid.UUID, dates []string) ([]EntryRow, error) {
	r.cardsAsked = append(r.cardsAsked, append([]string(nil), dates...))
	out := []EntryRow{}
	for _, e := range r.rows {
		for _, d := range dates {
			if e.LocalDate == d {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

func (r *dayRepo) CommentCounts(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]int, error) {
	return map[uuid.UUID]int{}, nil
}

func (r *dayRepo) MyReactions(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]string, error) {
	return map[uuid.UUID]string{}, nil
}

func (r *dayRepo) PostedCount(_ context.Context, _ uuid.UUID, date string) (int, error) {
	r.lockedAsked = append(r.lockedAsked, date)
	return r.posted, nil
}

func (r *dayRepo) NamesOnDay(_ context.Context, _ uuid.UUID, date string, _ int) ([]string, error) {
	r.lockedAsked = append(r.lockedAsked, date)
	return r.names, nil
}

// followsRepo is a social.Repository that follows `n` people.
type followsRepo struct {
	social.Repository
	n int
}

func (r followsRepo) FollowingCount(context.Context, uuid.UUID) (int, error) { return r.n, nil }

// dayFacts hands back fixed Board facts.
type dayFacts struct{ bf spin.BoardFacts }

func (f dayFacts) BoardFacts(context.Context, string) (spin.BoardFacts, error) { return f.bf, nil }
func (f dayFacts) ViewerClock(context.Context, string) (time.Time, *time.Location, error) {
	return f.bf.Now, f.bf.Zone, nil
}
func (f dayFacts) ZoneOf(context.Context, string) (*time.Location, string, error) {
	if f.bf.Zone == nil {
		return nil, "", spin.ErrZoneMissing
	}
	return f.bf.Zone, f.bf.Zone.String(), nil
}

const (
	dipDate     = "2026-10-09"
	earlierDate = "2026-10-08"
)

// dayWorld is a Board with posts on the day in play and on an earlier day
// the viewer also posted.
func dayWorld(t *testing.T, follows int, bf spin.BoardFacts) (*Service, *dayRepo) {
	t.Helper()
	dip, err := spin.ParseDate(dipDate)
	if err != nil {
		t.Fatal(err)
	}
	bf.DayInPlay, bf.Zone = dip, time.UTC
	friend := social.Person{ID: uuid.New(), Name: "Bob Brown", Username: "bob"}
	at := time.Date(2026, 10, 9, 20, 30, 0, 0, time.UTC)
	repo := &dayRepo{
		rows: []EntryRow{
			{ID: uuid.New(), Owner: friend, LocalDate: dipDate, TZName: "UTC", CreatedAt: at},
			{ID: uuid.New(), Owner: friend, LocalDate: dipDate, TZName: "UTC", CreatedAt: at.Add(-time.Minute)},
			{ID: uuid.New(), Owner: friend, LocalDate: earlierDate, TZName: "UTC", CreatedAt: at.Add(-24 * time.Hour)},
		},
		posted: 2,
		names:  []string{"Bob Brown", "Cara Cole"},
	}
	soc := social.NewService(followsRepo{n: follows}, nil)
	return NewService(repo, soc, dayFacts{bf: bf}, nil, nil), repo
}

func boardDates(b Board) string {
	out := []string{}
	for _, d := range b.Days {
		out = append(out, d.LocalDate)
	}
	return strings.Join(out, ",")
}

// (a) Unlocked with an earlier posted day: only the day in play is listed,
// whatever the limit, and next_before is nil.
func TestBoard_UnlockedListsOnlyTheDayInPlay(t *testing.T) {
	for _, limit := range []int{1, DefaultDays, MaxDays} {
		s, repo := dayWorld(t, 1, spin.BoardFacts{Posted: true})
		b, err := s.Board(context.Background(), uuid.New(), nil, limit)
		if err != nil {
			t.Fatal(err)
		}
		if b.State != StateUnlocked || b.Locked != nil || boardDates(b) != dipDate || len(b.Days[0].Cards) != 2 {
			t.Fatalf("limit %d: %+v, want only %s with its 2 cards", limit, b, dipDate)
		}
		if b.Days[0].Label != LabelToday || b.NextBefore != nil {
			t.Fatalf("limit %d: label %q next_before %v", limit, b.Days[0].Label, b.NextBefore)
		}
		if len(repo.cardsAsked) != 1 || strings.Join(repo.cardsAsked[0], ",") != dipDate {
			t.Fatalf("limit %d: Cards asked for %v, want only [%s]", limit, repo.cardsAsked, dipDate)
		}
	}
}

// (a) with `before`: the day in play is listed only when it is strictly
// before it; there is never an earlier page.
func TestBoard_UnlockedBeforeListsTheDayInPlayOnlyWhenItIsEarlier(t *testing.T) {
	for _, c := range []struct {
		before string
		want   string
	}{
		{"2026-10-10", dipDate},
		{dipDate, ""},
		{earlierDate, ""},
	} {
		s, repo := dayWorld(t, 1, spin.BoardFacts{Posted: true})
		before := c.before
		b, err := s.Board(context.Background(), uuid.New(), &before, DefaultDays)
		if err != nil {
			t.Fatal(err)
		}
		if b.State != StateUnlocked || boardDates(b) != c.want || b.Days == nil || b.NextBefore != nil {
			t.Fatalf("before %s: days %q next_before %v, want %q and nil", c.before, boardDates(b), b.NextBefore, c.want)
		}
		if c.want == "" && len(repo.cardsAsked) != 0 {
			t.Fatalf("before %s: Cards asked for %v, want no read", c.before, repo.cardsAsked)
		}
	}
}

// An unlocked day in play with no card left is not listed: never an empty
// day, and never an earlier day in its place.
func TestBoard_UnlockedWithNoCardListsNoDay(t *testing.T) {
	s, repo := dayWorld(t, 1, spin.BoardFacts{Posted: true})
	repo.rows = repo.rows[2:]
	b, err := s.Board(context.Background(), uuid.New(), nil, DefaultDays)
	if err != nil {
		t.Fatal(err)
	}
	if b.State != StateUnlocked || b.Days == nil || len(b.Days) != 0 || b.NextBefore != nil {
		t.Fatalf("no card on the day in play: %+v", b)
	}
}

// (b) Locked with an earlier posted day: no day is listed, no card is read,
// and the locked card's count and names for the day in play are as before.
func TestBoard_LockedListsNoDaysAndKeepsTheLockedCard(t *testing.T) {
	cat := "Meal"
	s, repo := dayWorld(t, 1, spin.BoardFacts{Action: spin.ActionLog, CategoryName: &cat, PostLate: true})
	b, err := s.Board(context.Background(), uuid.New(), nil, MaxDays)
	if err != nil {
		t.Fatal(err)
	}
	if b.State != StateLocked || b.Days == nil || len(b.Days) != 0 || b.NextBefore != nil {
		t.Fatalf("locked: %+v, want no days and next_before nil", b)
	}
	if len(repo.cardsAsked) != 0 {
		t.Fatalf("locked: Cards asked for %v, want no read", repo.cardsAsked)
	}
	l := b.Locked
	if l == nil || l.PostedCount != 2 || strings.Join(l.Names, ",") != "Bob,Cara" || l.Category == nil || *l.Category != cat ||
		l.Action != spin.ActionLog || !l.PostLate {
		t.Fatalf("the locked card: %+v", l)
	}
	if strings.Join(repo.lockedAsked, ",") != dipDate+","+dipDate {
		t.Fatalf("the locked card read %v, want the day in play twice", repo.lockedAsked)
	}
}

// (c) Skipped with an earlier posted day, and no follows: no day is listed
// and no card is read.
func TestBoard_SkippedAndNoFollowsListNoDays(t *testing.T) {
	for _, c := range []struct {
		name    string
		follows int
		bf      spin.BoardFacts
		state   string
	}{
		{"skipped", 1, spin.BoardFacts{Skipped: true}, StateSkipped},
		{"no follows", 0, spin.BoardFacts{Posted: true}, StateNoFollows},
	} {
		s, repo := dayWorld(t, c.follows, c.bf)
		b, err := s.Board(context.Background(), uuid.New(), nil, MaxDays)
		if err != nil {
			t.Fatal(err)
		}
		if b.State != c.state || b.Locked != nil || b.Days == nil || len(b.Days) != 0 || b.NextBefore != nil {
			t.Fatalf("%s: %+v, want no days, no locked card, next_before nil", c.name, b)
		}
		if len(repo.cardsAsked) != 0 || len(repo.lockedAsked) != 0 {
			t.Fatalf("%s: read cards %v and the locked card %v, want neither", c.name, repo.cardsAsked, repo.lockedAsked)
		}
	}
}
