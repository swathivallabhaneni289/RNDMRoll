package postgres

import (
	"context"

	"github.com/google/uuid"

	"github.com/swathivallabhaneni289/RNDMRoll/internal/board"
)

// PersonEntries implements board.Repository: owner's entries the viewer may
// see (visibleOwner, with the cut-off dayInPlay, nil for none: the earlier
// of the viewer's day in play and the owner's), newest first, strictly
// before the date `before` when set, at most limit. So a follower sees every
// older post, and one of the day in play once they posted it (developer,
// 2026-11-28). One owner has at most one entry a day
// (entries_one_per_day), so the date is a full place in this order, and it
// needs no row of its own: an entry deleted after a page was read leaves the
// next page whole.
func (r *BoardRepo) PersonEntries(ctx context.Context, viewer, owner uuid.UUID, dayInPlay, before *string, limit int) ([]board.EntryRow, error) {
	rows, err := r.pool.Query(ctx, boardEntrySelect+`
		where e.user_id = $2 and e.user_id <> $1 and `+visibleOwner("$5::date")+`
		  and ($3::date is null or e.local_date < $3::date)
		order by e.local_date desc, e.created_at desc, e.id desc
		limit $4`, viewer, owner, before, limit, dayInPlay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []board.EntryRow{}
	for rows.Next() {
		e, err := scanBoardEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err := r.photosOf(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// PostCount implements board.Repository: owner's posts that are not
// archived, that moderation leaves to the viewer (postShownTo) and whose day
// is open to them (dayOpenTo, with the cut-off dayInPlay, nil for none). With
// the cut-off PersonEntries gets, for a follower with no block that is its
// rule, so the figure is the grid's length. It does not ask for the follow: anyone who can open the page sees
// the figure (PROF-03).
func (r *BoardRepo) PostCount(ctx context.Context, viewer, owner uuid.UUID, dayInPlay *string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		select count(*) from entries e
		where e.user_id = $2 and e.archived_at is null and `+postShownTo("$1::uuid", "e")+`
		  and `+dayOpenTo("$1::uuid", "e", "$3::date"), viewer, owner, dayInPlay).Scan(&n)
	return n, err
}
