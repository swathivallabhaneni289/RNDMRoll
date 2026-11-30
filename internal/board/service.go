package board

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/swathivallabhaneni289/RNDMRoll/internal/clock"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/social"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/spin"
)

// Repository is the board's storage. The list reads apply the same rule as
// social.CanView in SQL: the viewer's own entries, and the entries of people
// the viewer follows (accepted) with no block either way and not archived,
// on dates before the cut-off the caller passes (openBefore: the earlier of
// the viewer's and the owner's day in play) or dates the viewer posted, that
// the viewer did not report and that are not hidden while under review. The
// Board's cards keep the strict form: only dates the viewer posted. A
// removed entry is on no list, its owner's included. Archived entries are
// left off every list, the owner's own included (the owner reads them on the
// post page). Comments follow the same moderation rules, with the writer as
// their owner.
type Repository interface {
	// EntryFor reads any entry (any owner) with what moderation says about it
	// for viewer: Removed, UnderReview and Reported, read in the same
	// statement. ErrNotFound when missing.
	EntryFor(ctx context.Context, viewer, id uuid.UUID) (EntryRow, error)
	// Cards are the visible entries on those dates, newest first, each on a
	// date the viewer posted (the strict rule, with no day in play). The
	// Board asks for one date, the day in play, once the viewer posted it.
	Cards(ctx context.Context, viewer uuid.UUID, dates []string) ([]EntryRow, error)
	// PersonEntries are owner's entries the viewer may see (the same rule,
	// with the cut-off dayInPlay, YYYY-MM-DD, nil for none: openBefore),
	// newest first, strictly before the date `before` when set, at most
	// limit.
	PersonEntries(ctx context.Context, viewer, owner uuid.UUID, dayInPlay, before *string, limit int) ([]EntryRow, error)
	// PostCount is how many posts owner has, archived ones left out, the
	// ones moderation keeps from viewer (removed, under review, reported by
	// them) left out, and only on dates open to viewer (before the cut-off
	// dayInPlay, or posted by them). With the same cut-off as PersonEntries,
	// for a follower that is exactly what the grid can show.
	PostCount(ctx context.Context, viewer, owner uuid.UUID, dayInPlay *string) (int, error)
	// CommentCounts and MyReactions are the viewer's view of entryIDs.
	// CommentCounts counts what the post page lists: comments by someone
	// with a block with the viewer, and those moderation keeps from the
	// viewer, are not counted, and neither are the replies under them.
	CommentCounts(ctx context.Context, viewer uuid.UUID, entryIDs []uuid.UUID) (map[uuid.UUID]int, error)
	MyReactions(ctx context.Context, viewer uuid.UUID, entryIDs []uuid.UUID) (map[uuid.UUID]string, error)
	// PostedCount is how many people the viewer follows have a post on date
	// that the viewer will see once they post: the posts NamesOnDay names,
	// so the locked card's number and names always agree.
	PostedCount(ctx context.Context, viewer uuid.UUID, date string) (int, error)
	// NamesOnDay are the names of people the viewer follows with a visible
	// entry on date, in posting order.
	NamesOnDay(ctx context.Context, viewer uuid.UUID, date string, limit int) ([]string, error)
	// Comments of an entry, oldest first (top-level comments and replies
	// alike, with ParentID set on a reply), without writers who have a block
	// with the viewer and without the comments moderation keeps from them.
	// Thread puts them in page order, and drops the replies whose top-level
	// comment is not there.
	Comments(ctx context.Context, viewer, entryID uuid.UUID) ([]CommentRow, error)
	// Received are the likes on owner's entry (any stored name counts),
	// newest change first, without people who have a block with the owner,
	// whose account is gone or who no longer follow the owner.
	Received(ctx context.Context, owner, entryID uuid.UUID) ([]Received, error)
	// SetReaction stores userID's like on the entry under the name reaction.
	// inserted is true only when this call made the row: the same name sent
	// again, or a change of the stored name, is false. ErrNotFound when the
	// entry or the account went away meanwhile.
	SetReaction(ctx context.Context, entryID, userID uuid.UUID, reaction string, at time.Time) (inserted bool, err error)
	ClearReaction(ctx context.Context, entryID, userID uuid.UUID) error
	// InsertComment writes a comment; parentID is the top-level comment of a
	// reply, nil for a top-level comment. ErrNotFound when the entry or the
	// parent went away. A photo file belongs to one comment: when it is
	// already on this writer's comment on the same post and thread with the
	// same words, that comment was sent again after its answer was lost, and
	// it comes back with its stored id and time and made false. Any other
	// use of a file already taken is FieldProblem photo invalid.
	InsertComment(ctx context.Context, entryID, userID uuid.UUID, body string, at time.Time, parentID *uuid.UUID, photoKey *string) (id uuid.UUID, createdAt time.Time, made bool, err error)
	// CommentByID reads a comment with its entry's owner. ErrNotFound when
	// missing, and when an admin removed it, the comment it answers or its
	// post: those are gone for everyone, their writer and the post's owner
	// included, so no delete, hide or report reaches them.
	CommentByID(ctx context.Context, id uuid.UUID) (CommentRow, error)
	// DeleteComment deletes a comment and its replies and returns the photo
	// keys they carried, for the caller to remove the files. A file that a
	// post's photo also names is left out.
	DeleteComment(ctx context.Context, id uuid.UUID) ([]string, error)
	// SetCommentHidden hides (at set) or shows (at nil) a comment.
	// ErrNotFound when it went away or an admin removed it.
	SetCommentHidden(ctx context.Context, id uuid.UUID, at *time.Time) error
	// ReportPost and ReportComment keep a report: one per reporter and post
	// or comment. A second one is ErrNotFound and changes nothing: the first
	// reason, and a post's title kept with it, stay, and a closed report is
	// not opened again. So of two that race, one is kept and one is a miss.
	// A post or comment removed meanwhile is ErrNotFound too. hid is true
	// for the one report that made it hidden while under review (the
	// social.ReviewThreshold-th open one), false for every other. That one
	// also logs it for the owner's bell at ownerAt, the owner's own clock,
	// which the bell reads the log by; at is the reporter's.
	ReportPost(ctx context.Context, reporter, entryID, owner uuid.UUID, title, reason string, at, ownerAt time.Time) (hid bool, err error)
	ReportComment(ctx context.Context, reporter, commentID, author uuid.UUID, body, reason string, at, ownerAt time.Time) (hid bool, err error)
}

// Facts is the spin slice's view of the viewer and of a post's owner
// (spin.Service). ZoneOf is read for an owner only, for their day in play
// (openBefore).
type Facts interface {
	BoardFacts(ctx context.Context, userID string) (spin.BoardFacts, error)
	ViewerClock(ctx context.Context, userID string) (time.Time, *time.Location, error)
	ZoneOf(ctx context.Context, userID string) (*time.Location, string, error)
}

// Service is the board use cases.
type Service struct {
	repo     Repository
	social   *social.Service
	facts    Facts
	clk      clock.Clock
	photoURL func(string) string
	notify   CommentNotifier
	// reports hears about every report kept (SetReportNotifier).
	reports social.ReportNotifier
}

// CommentNotifier hears about every new comment and reply, and every new
// like (the phone push, internal/push). It works in the background and never
// fails the request. Liked is told only when the like's row was made: a like
// sent again with the same name, or one whose stored name changed, is not
// news.
type CommentNotifier interface {
	CommentAdded(commentID uuid.UUID)
	Liked(entryID, likerID uuid.UUID)
}

// SetCommentNotifier sets who hears about new comments, replies and likes;
// nil for no one. The name stayed from before likes were pushed.
func (s *Service) SetCommentNotifier(n CommentNotifier) {
	s.notify = n
}

// SetReportNotifier sets who hears about reports of posts and comments; nil
// for no one.
func (s *Service) SetReportNotifier(n social.ReportNotifier) {
	s.reports = n
}

// NewService builds a Service. photoURL turns a storage key into its link;
// it is called only for entries the viewer may see.
func NewService(repo Repository, soc *social.Service, facts Facts, clk clock.Clock, photoURL func(string) string) *Service {
	return &Service{repo: repo, social: soc, facts: facts, clk: clk, photoURL: photoURL}
}

// viewerClock is the viewer's now and stored zone (spin.ViewerClock), with
// a nil zone and no error while the viewer has no readable zone yet. It
// reads no lock.
func (s *Service) viewerClock(ctx context.Context, viewer uuid.UUID) (time.Time, *time.Location, error) {
	now, zone, err := s.facts.ViewerClock(ctx, viewer.String())
	if errors.Is(err, spin.ErrZoneMissing) {
		return now, nil, nil
	}
	if err != nil {
		return time.Time{}, nil, err
	}
	return now, zone, nil
}

// openBefore is the cut-off for owner's posts as the viewer sees them, as
// YYYY-MM-DD: a followed person's post dated before it is open without the
// viewer's own post that day (developer, 2026-11-28). It is the earlier of
// the viewer's day in play and the owner's, both at the viewer's now, each
// in their own stored zone (openBeforeAt). nil when the viewer (viewerZone
// nil) or the owner has no readable zone: then only the days the viewer
// posted are open. It reads the owner's zone, and no lock.
func (s *Service) openBefore(ctx context.Context, owner uuid.UUID, now time.Time, viewerZone *time.Location) (*string, error) {
	if viewerZone == nil {
		return nil, nil
	}
	ownerZone, _, err := s.facts.ZoneOf(ctx, owner.String())
	if errors.Is(err, spin.ErrZoneMissing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return openBeforeAt(now, viewerZone, ownerZone), nil
}

// personOpenBefore is openBefore for owner's person page, with the viewer's
// clock read here.
func (s *Service) personOpenBefore(ctx context.Context, viewer, owner uuid.UUID) (*string, error) {
	now, zone, err := s.viewerClock(ctx, viewer)
	if err != nil {
		return nil, err
	}
	return s.openBefore(ctx, owner, now, zone)
}

// openBeforeAt is the earlier of spin.DayInPlay(now, viewerZone) and
// spin.DayInPlay(now, ownerZone), the plain 8 PM rule, never the Board's
// move to today's own date (BoardFacts). So it is never later than the
// viewer's Board day, and the Board's day always still needs the viewer's
// post. The owner's day is there because the viewer's alone is theirs to
// move: POST /v1/time-zone takes any zone at once, and a zone further east
// would put a friend's post of the day in play before it. The viewer cannot
// move the owner's zone, so a same-zone friend's day in play waits for the
// viewer's post whatever zone the viewer stores. A viewer east of a friend
// waits for the friend's 8 PM too. nil when either zone is nil.
func openBeforeAt(now time.Time, viewerZone, ownerZone *time.Location) *string {
	if viewerZone == nil || ownerZone == nil {
		return nil
	}
	d, _ := spin.DayInPlay(now, viewerZone)
	if o, _ := spin.DayInPlay(now, ownerZone); o.Before(d) {
		d = o
	}
	v := d.String()
	return &v
}

// beforeDayInPlay says whether date (YYYY-MM-DD) is before dayInPlay, the
// cut-off (openBefore). No cut-off, or a date that does not read, is false:
// the strict rule.
func beforeDayInPlay(date string, dayInPlay *string) bool {
	if dayInPlay == nil {
		return false
	}
	d, err := spin.ParseDate(date)
	if err != nil {
		return false
	}
	dip, err := spin.ParseDate(*dayInPlay)
	if err != nil {
		return false
	}
	return d.Before(dip)
}

// link builds a photo link only when the rule allows the viewer to see it.
func (s *Service) link(f social.Facts, key string) string {
	if !social.CanView(f) || s.photoURL == nil || key == "" {
		return ""
	}
	return s.photoURL(key)
}

// Board returns the Board. It shows only the day in play (spin.DayInPlay):
// when the viewer posted it (unlocked), Days holds that one day, unless
// `before` is set and the day in play is not strictly before it. Locked,
// skipped and no_follows list no days, so earlier days never show; they live
// on each person's page (PersonPosts). NextBefore is always nil. limit is 1
// to MaxDays, checked by the caller; with at most one day it changes nothing.
func (s *Service) Board(ctx context.Context, viewer uuid.UUID, before *string, limit int) (Board, error) {
	bf, err := s.facts.BoardFacts(ctx, viewer.String())
	if err != nil {
		return Board{}, err
	}
	follows, err := s.social.FollowsAnyone(ctx, viewer)
	if err != nil {
		return Board{}, err
	}
	out := Board{
		State:    Decide(follows, bf.Posted, bf.Skipped),
		DayLabel: DayLabelToday,
		Days:     []Day{},
	}
	if bf.LateWindow {
		out.DayLabel = DayLabelLastNight
	}
	if out.State == StateNoFollows {
		return out, nil
	}
	dip := bf.DayInPlay.String()
	if out.State == StateLocked {
		n, err := s.repo.PostedCount(ctx, viewer, dip)
		if err != nil {
			return Board{}, err
		}
		names, err := s.repo.NamesOnDay(ctx, viewer, dip, MaxNames)
		if err != nil {
			return Board{}, err
		}
		first := make([]string, 0, len(names))
		for _, n := range names {
			first = append(first, FirstName(n))
		}
		out.Locked = &Locked{PostedCount: n, Names: first, Category: bf.CategoryName, Action: bf.Action, PostLate: bf.PostLate}
	}

	// Only the day in play is ever listed, and only once the viewer posted
	// it. Under a lock or a skip no day is listed, earlier ones included.
	if out.State != StateUnlocked {
		return out, nil
	}
	if before != nil {
		b, err := spin.ParseDate(*before)
		if err != nil {
			return Board{}, &FieldProblem{Field: "before", Reason: "invalid"}
		}
		if !bf.DayInPlay.Before(b) {
			return out, nil
		}
	}
	rows, err := s.repo.Cards(ctx, viewer, []string{dip})
	if err != nil {
		return Board{}, err
	}
	cards, err := s.cardsOf(ctx, viewer, rows, bf.Zone)
	if err != nil {
		return Board{}, err
	}
	// A day with no card left (the viewer's own post deleted or archived,
	// nobody else posted) is not listed: never an empty day.
	if len(cards) > 0 {
		out.Days = append(out.Days, Day{LocalDate: dip, Label: LabelToday, Cards: cards})
	}
	return out, nil
}

// cardsOf turns visible rows into cards with the viewer's counts.
func (s *Service) cardsOf(ctx context.Context, viewer uuid.UUID, rows []EntryRow, zone *time.Location) ([]Card, error) {
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	counts, err := s.repo.CommentCounts(ctx, viewer, ids)
	if err != nil {
		return nil, err
	}
	mine, err := s.repo.MyReactions(ctx, viewer, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Card, 0, len(rows))
	for _, r := range rows {
		// Every listed row passed the rule in SQL: the viewer's own, or a
		// followed person's on a date the viewer posted (Cards keeps the
		// strict rule), with no block, and nothing moderation keeps from the
		// viewer.
		f := social.Facts{IsOwner: r.Owner.ID == viewer, Follows: true, ViewerPostedDay: true}
		out = append(out, s.cardOf(r, f, viewer, counts[r.ID], mine, zone))
	}
	return out, nil
}

func (s *Service) cardOf(r EntryRow, f social.Facts, viewer uuid.UUID, comments int, mine map[uuid.UUID]string, zone *time.Location) Card {
	c := Card{
		EntryID:         r.ID,
		Author:          r.Owner,
		Mine:            r.Owner.ID == viewer,
		LocalDate:       r.LocalDate,
		CategoryID:      r.CategoryID,
		CategoryName:    r.CategoryName,
		Title:           r.Title,
		Stars:           r.Stars,
		Reaction:        r.Reaction,
		Late:            r.Late,
		PostedAt:        r.CreatedAt,
		PostedLocalTime: spin.PostedLocalTime(r.CreatedAt, r.TZName, zone),
		CommentCount:    comments,
		// Only the owner is told: anyone else never gets the card at all.
		UnderReview: r.UnderReview && r.Owner.ID == viewer,
	}
	if len(r.Photos) > 0 {
		c.PhotoURL = s.link(f, r.Photos[0].Key)
	}
	if name, ok := mine[r.ID]; ok {
		n := name
		c.MyReaction = &n
	}
	return c
}

// visible reads an entry and the facts for the viewer; a missing entry and
// one the viewer may not see are both ErrNotFound. It gates the post page,
// reactions, comments, replies and both reports, so a removed post, one under
// review and one the viewer reported are all a miss there too. A friend's
// post dated before the cut-off (openBefore: the earlier of the viewer's day
// in play and the friend's) passes without the viewer's own post that day,
// so it opens, takes a like and a comment and can be reported.
func (s *Service) visible(ctx context.Context, viewer, entryID uuid.UUID) (EntryRow, social.Facts, error) {
	now, zone, err := s.viewerClock(ctx, viewer)
	if err != nil {
		return EntryRow{}, social.Facts{}, err
	}
	return s.visibleAt(ctx, viewer, entryID, now, zone)
}

// visibleAt is visible with the viewer's now and zone already read (zone
// nil for none).
func (s *Service) visibleAt(ctx context.Context, viewer, entryID uuid.UUID, now time.Time, zone *time.Location) (EntryRow, social.Facts, error) {
	row, err := s.repo.EntryFor(ctx, viewer, entryID)
	if err != nil {
		return EntryRow{}, social.Facts{}, err
	}
	f, err := s.social.ViewFacts(ctx, viewer, row.Owner.ID, row.LocalDate, row.Archived)
	if err != nil {
		return EntryRow{}, social.Facts{}, err
	}
	// Moderation's facts come with the entry row, like Archived: ViewFacts
	// reads nothing for the owner, who still must not see a removed post.
	f.Removed, f.UnderReview, f.Reported = row.Removed, row.UnderReview, row.Reported
	// The cut-off comes from the viewer's clock and the two stored zones,
	// read here, never from the database's clock. The owner's zone is the
	// one the grid and the Posts figure use too (personOpenBefore), so a
	// tile always opens its post page. It is read only when it decides the
	// answer: a follower who did not post that day. It is set on the facts
	// the caller keeps, so the photo links, CanReact and CanComment follow
	// it too.
	if !f.IsOwner && f.Follows && !f.ViewerPostedDay {
		dip, err := s.openBefore(ctx, row.Owner.ID, now, zone)
		if err != nil {
			return EntryRow{}, social.Facts{}, err
		}
		f.BeforeDayInPlay = beforeDayInPlay(row.LocalDate, dip)
	}
	if !social.CanView(f) {
		return EntryRow{}, social.Facts{}, ErrNotFound
	}
	return row, f, nil
}

// Post returns the post page. The viewer needs a stored zone (the labels).
func (s *Service) Post(ctx context.Context, viewer, entryID uuid.UUID) (Post, error) {
	now, zone, err := s.facts.ViewerClock(ctx, viewer.String())
	if err != nil {
		return Post{}, err
	}
	row, f, err := s.visibleAt(ctx, viewer, entryID, now, zone)
	if err != nil {
		return Post{}, err
	}
	ids := []uuid.UUID{row.ID}
	mine, err := s.repo.MyReactions(ctx, viewer, ids)
	if err != nil {
		return Post{}, err
	}
	rows, err := s.visibleComments(ctx, viewer, row.ID)
	if err != nil {
		return Post{}, err
	}
	comments := make([]Comment, 0, len(rows))
	for _, c := range rows {
		comments = append(comments, s.commentOf(c, viewer, row.Owner.ID, now, zone))
	}
	p := Post{
		Card:        s.cardOf(row, f, viewer, len(comments), mine, zone),
		Note:        row.Note,
		Photos:      make([]Photo, 0, len(row.Photos)),
		Comments:    comments,
		CanReact:    social.CanReact(f),
		CanComment:  social.CanComment(f, row.CommentsOff),
		CommentsOff: row.CommentsOff,
	}
	for _, ph := range row.Photos {
		p.Photos = append(p.Photos, Photo{ID: ph.ID, URL: s.link(f, ph.Key), Position: ph.Position})
	}
	if f.IsOwner {
		if p.Received, err = s.repo.Received(ctx, viewer, row.ID); err != nil {
			return Post{}, err
		}
	}
	return p, nil
}

// visibleComments are the comments of an entry the viewer may see, in page
// order (Thread): each top-level comment followed by its replies.
func (s *Service) visibleComments(ctx context.Context, viewer, entryID uuid.UUID) ([]CommentRow, error) {
	rows, err := s.repo.Comments(ctx, viewer, entryID)
	if err != nil {
		return nil, err
	}
	return Thread(rows), nil
}

func (s *Service) commentOf(c CommentRow, viewer, owner uuid.UUID, now time.Time, zone *time.Location) Comment {
	return Comment{
		ID:        c.ID,
		Author:    c.Author,
		Text:      c.Body,
		At:        c.CreatedAt,
		AtLabel:   spin.ViewerLabel(c.CreatedAt, now, zone),
		CanDelete: social.CanDeleteComment(c.Author.ID == viewer, owner == viewer),
		CanHide:   owner == viewer && c.Author.ID != viewer,
		// The writer of a hidden comment is never told it is hidden.
		Hidden:   c.Hidden && owner == viewer,
		ParentID: c.ParentID,
		// Only comments the viewer may read reach here, so the link is fine.
		PhotoURL: s.commentPhotoURL(c.PhotoKey),
		// Only its writer is told; the post's owner never gets it at all.
		UnderReview: c.UnderReview && c.Author.ID == viewer,
	}
}

// commentPhotoURL signs a comment's photo whatever the comment, so a caller
// must run visible() on the post first and pass only comments the viewer may
// read (visibleComments: no block either way, hidden ones only for their
// writer and the post's owner). It never checks that itself.
func (s *Service) commentPhotoURL(key *string) string {
	if key == nil || *key == "" || s.photoURL == nil {
		return ""
	}
	return s.photoURL(*key)
}

// SetReaction sets (a name) or clears (nil) the viewer's reaction, which is
// the like (BRD-06: the app sends "love" or nil). Order: the post must be
// visible, not the viewer's own, then the name valid. Comments being off
// never refuses it. A new like is also pushed to the post's owner
// (developer, 2026-11-25: "it should send notifications"), in the background
// by the bell's rules and the Likes switch (internal/push, Notifier.Liked):
// only when the row was made, so the same like sent again, or a change of
// its stored name, is never pushed.
func (s *Service) SetReaction(ctx context.Context, viewer, entryID uuid.UUID, reaction *string) (*string, error) {
	row, f, err := s.visible(ctx, viewer, entryID)
	if err != nil {
		return nil, err
	}
	if f.IsOwner {
		return nil, ErrOwnPost
	}
	if reaction == nil {
		return nil, s.repo.ClearReaction(ctx, row.ID, viewer)
	}
	if !spin.IsReaction(*reaction) {
		return nil, &FieldProblem{Field: "reaction", Reason: "invalid"}
	}
	inserted, err := s.repo.SetReaction(ctx, row.ID, viewer, *reaction, s.clk.NowFor(viewer.String()).UTC())
	if err != nil {
		return nil, err
	}
	if inserted && s.notify != nil {
		s.notify.Liked(row.ID, viewer)
	}
	name := *reaction
	return &name, nil
}

// AddComment writes a comment, or a reply when parentID is set. Order: the
// post must be visible, comments on, the parent (when set) a comment on this
// post the viewer can see, then the text valid. A reply to a reply is stored
// under that reply's top-level comment (one level). A photo comment sent
// again after its answer was lost gives back the comment already made
// (Repository.InsertComment), with no second push.
func (s *Service) AddComment(ctx context.Context, viewer, entryID uuid.UUID, text string, parentID *uuid.UUID, photoKey *string) (Comment, error) {
	row, f, err := s.visible(ctx, viewer, entryID)
	if err != nil {
		return Comment{}, err
	}
	if row.CommentsOff {
		return Comment{}, ErrCommentsOff
	}
	if !social.CanComment(f, row.CommentsOff) {
		return Comment{}, ErrNotFound
	}
	var top *uuid.UUID
	if parentID != nil {
		if top, err = s.replyParent(ctx, viewer, row.ID, *parentID); err != nil {
			return Comment{}, err
		}
	}
	clean := CleanComment
	if photoKey != nil {
		clean = CleanCommentWithPhoto
	}
	body, problem := clean(text)
	if problem != nil {
		return Comment{}, problem
	}
	now, zone, err := s.facts.ViewerClock(ctx, viewer.String())
	if errors.Is(err, spin.ErrZoneMissing) {
		now, zone, err = s.clk.NowFor(viewer.String()), time.UTC, nil
	}
	if err != nil {
		return Comment{}, err
	}
	now = now.UTC()
	// The writer is looked up before anything is stored: an account hidden
	// from everyone (the admin's own) is refused here, never after a write.
	me, err := s.social.Person(ctx, viewer)
	if err != nil {
		return Comment{}, err
	}
	id, createdAt, made, err := s.repo.InsertComment(ctx, row.ID, viewer, body, now, top, photoKey)
	if err != nil {
		return Comment{}, err
	}
	// A comment sent again was pushed when it was made.
	if made && s.notify != nil {
		s.notify.CommentAdded(id)
	}
	return s.commentOf(CommentRow{ID: id, EntryID: row.ID, Author: me, EntryOwner: row.Owner.ID, Body: body, CreatedAt: createdAt, ParentID: top, PhotoKey: photoKey},
		viewer, row.Owner.ID, now, zone), nil
}

// visibleComment finds a comment among the comments of the entry the viewer
// can see (the same list as the post page). ErrNotFound when it is not
// there: missing, on another post, or kept from the viewer by a block, the
// post's owner's hide or moderation, on it or on the comment it answers.
func (s *Service) visibleComment(ctx context.Context, viewer, entryID, id uuid.UUID) (CommentRow, error) {
	rows, err := s.visibleComments(ctx, viewer, entryID)
	if err != nil {
		return CommentRow{}, err
	}
	for _, c := range rows {
		if c.ID == id {
			return c, nil
		}
	}
	return CommentRow{}, ErrNotFound
}

// replyParent finds the comment a reply answers (visibleComment) and returns
// the top-level comment the reply is stored under.
func (s *Service) replyParent(ctx context.Context, viewer, entryID, parentID uuid.UUID) (*uuid.UUID, error) {
	c, err := s.visibleComment(ctx, viewer, entryID, parentID)
	if err != nil {
		return nil, err
	}
	top := c.ID
	if c.ParentID != nil {
		top = *c.ParentID
	}
	return &top, nil
}

// DeleteComment deletes a comment for its writer or the post's owner.
// Deleting a top-level comment deletes its replies (the database cascades).
// One an admin removed is ErrNotFound (CommentByID), so it stays for its 30
// days; one under review may still be deleted.
func (s *Service) DeleteComment(ctx context.Context, viewer, commentID uuid.UUID) ([]string, error) {
	c, err := s.repo.CommentByID(ctx, commentID)
	if err != nil {
		return nil, err
	}
	if !social.CanDeleteComment(c.Author.ID == viewer, c.EntryOwner == viewer) {
		return nil, ErrNotFound
	}
	return s.repo.DeleteComment(ctx, commentID)
}
