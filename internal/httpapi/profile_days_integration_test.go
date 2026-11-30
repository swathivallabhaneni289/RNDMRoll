package httpapi

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"
)

// The developer, 2026-11-28: "Their profiles should be visible all the
// times. Their boards are the stuff that should be shown when I post. The
// grid is located in the profile page. That should be visible." So a
// friend's post dated before the viewer's day in play shows on their person
// page and post page, and takes a like and a comment, without the viewer's
// own post that day. A post of the day in play still waits for the viewer's
// post, so the Board's "post yours first" is never bypassed through a
// profile. The Board itself is unchanged: the day in play only, once the
// viewer posted it. Every other rule holds as before.

// postPage reads p's post page of entry and wants it found.
func (w *modWorld) postPage(p feedPerson, entry string) map[string]any {
	w.t.Helper()
	return w.ok(p, http.MethodGet, "/v1/posts/"+entry, nil)
}

// wantPostOpen wants entry's post page open to p with its photos signed and
// the heart and the comment box offered.
func (w *modWorld) wantPostOpen(p feedPerson, entry, label string) {
	w.t.Helper()
	post := w.postPage(p, entry)
	photos, _ := post["photos"].([]any)
	if dig(w.t, post, "card", "entry_id") != entry || dig(w.t, post, "card", "photo_url") == "" ||
		len(photos) != 1 || photos[0].(map[string]any)["url"] == "" ||
		post["can_react"] != true || post["can_comment"] != true {
		w.t.Fatalf("%s: the post page as %s: %v", label, p.name, post)
	}
}

// wantPostShut wants entry's post page, its heart and its comment box shut
// to p, each answering as a post that is not there.
func (w *modWorld) wantPostShut(p feedPerson, entry, label string) {
	w.t.Helper()
	spinpostsWantPostHidden(w.feedWorld, p, entry, label)
	w.call(p, http.MethodPost, "/v1/posts/"+entry+"/reaction", map[string]any{"reaction": "love"}, http.StatusNotFound)
	w.call(p, http.MethodPost, "/v1/posts/"+entry+"/comments", map[string]any{"text": "hi"}, http.StatusNotFound)
}

// (a), (b) and (c): an older post shows on the person page, counts, opens,
// takes a like and a comment; the day in play's post waits for the viewer's
// own post, on the person page and the post page alike; the Board lists the
// day in play only, and only once the viewer posted it.
func TestProfileDaysIntegration_OlderPostsShowAndTheDayInPlayWaits(t *testing.T) {
	w := newModWorld(t)
	a := w.person("pd2_alice", "Alice Ames")
	b := w.person("pd2_bob", "Bob Brown")
	w.followAccepted(a, b)

	w.post(a, "2026-10-05")
	older := w.post(b, "2026-10-06") // a day Alice did not post
	const day = "2026-10-08"
	today := w.post(b, day) // the clock is at 8:30 PM: Oct 8 is in play

	// (a) The older post shows and counts; today's waits.
	if ids, posts := w.grid(a, b); !slices.Equal(ids, []string{older}) || posts != 1 {
		t.Fatalf("Bob's page before Alice posts: %v, Posts %v, want only the older post, counted", ids, posts)
	}
	w.wantPostOpen(a, older, "the older post")
	w.ok(a, http.MethodPost, "/v1/posts/"+older+"/reaction", map[string]any{"reaction": "love"})
	comment := w.reply(a, older, "Still great", "")["id"].(string)
	post := w.postPage(b, older)
	if ids, _ := commentIDs(t, post); !slices.Equal(ids, []string{comment}) {
		t.Fatalf("Bob's older post's comments: %v, want Alice's", ids)
	}
	if n := w.likeCount(b, older); n != 1 {
		t.Fatalf("Bob's older post's likes: %v, want Alice's", n)
	}
	if got := w.bell(b); !has(got, "comment:"+comment) || !has(got, "like:"+older+":"+a.id) {
		t.Fatalf("Bob's bell: %v, want Alice's comment and like", got)
	}
	// Bob answers on his older post: the reply is in Alice's bell and goes to
	// her phone, though she never posted that day.
	answer := w.reply(b, older, "Thanks", comment)["id"].(string)
	if got := w.bell(a); !has(got, "reply:"+answer) {
		t.Fatalf("Alice's bell: %v, want Bob's reply on the older post", got)
	}
	if got := w.pushTo(answer); !slices.Equal(got, []string{"reply:" + a.id}) {
		t.Fatalf("the reply's push: %v, want Alice", got)
	}

	// (b) Today's post is shut everywhere until Alice posts today.
	w.wantPostShut(a, today, "today's post before Alice posts")

	// (c) The Board is locked, names Bob for today only, and lists no day:
	// the older post that now shows on his page is not on it.
	if locked := w.board(a, "?limit=10"); locked["state"] != "locked" || len(locked["days"].([]any)) != 0 {
		t.Fatalf("Alice's Board before she posts: %v", locked)
	}
	if names, n := w.locked(a); !slices.Equal(names, []string{"Bob"}) || n != 1 {
		t.Fatalf("the locked card: %v, %v", names, n)
	}

	w.post(a, day)

	// (b) Now today's post shows too, newest first, and counts.
	if ids, posts := w.grid(a, b); !slices.Equal(ids, []string{today, older}) || posts != 2 {
		t.Fatalf("Bob's page after Alice posts: %v, Posts %v", ids, posts)
	}
	w.wantPostOpen(a, today, "today's post after Alice posts")

	// (c) The Board lists today only: Bob's and Alice's posts of Oct 8, never
	// the older one.
	got := w.board(a, "?limit=10")
	if got["state"] != "unlocked" || !slices.Equal(spinpostsDays(t, got), []string{day}) || got["next_before"] != nil {
		t.Fatalf("Alice's Board after she posts: %v", got)
	}
	if ids := cardIDs(t, got); !has(ids, today) || has(ids, older) || len(ids) != 2 {
		t.Fatalf("Alice's Board cards: %v, want today's two", ids)
	}
}

// (d) Privacy still holds on an older post, the very case the new rule
// opened: not following, a pending request, a block either way, archived,
// removed, under review and reported all keep it shut, from the person page,
// its Posts figure and the post page.
func TestProfileDaysIntegration_OlderPostsStayPrivate(t *testing.T) {
	w := newModWorld(t)
	o := w.person("pp2_olive", "Olive Owner")
	v := w.person("pp2_vera", "Vera Viewer")
	stranger := w.person("pp2_sam", "Sam Stranger")
	asker := w.person("pp2_ria", "Ria Requester")
	reporters := []feedPerson{w.person("pp2_rae", "Rae One"), w.person("pp2_rex", "Rex Two"), w.person("pp2_roy", "Roy Three")}
	for _, p := range append([]feedPerson{v}, reporters...) {
		w.followAccepted(p, o)
	}
	w.follow(asker, o)

	plain := w.post(o, "2026-10-01")
	archived := w.post(o, "2026-10-02")
	removed := w.post(o, "2026-10-03")
	reviewed := w.post(o, "2026-10-04")
	reported := w.post(o, "2026-10-05")
	// Vera posts Oct 8 only, so every one of Olive's posts is on a day
	// before her day in play that she did not post.
	w.post(v, "2026-10-08")

	all := []string{reported, reviewed, removed, archived, plain}
	if ids, posts := w.grid(v, o); !slices.Equal(ids, all) || posts != 5 {
		t.Fatalf("Olive's page as Vera before: %v, Posts %v", ids, posts)
	}

	// Not following, and a pending request: the head only, every post shut.
	for _, p := range []feedPerson{stranger, asker} {
		page := w.ok(p, http.MethodGet, "/v1/people/"+o.id, nil)
		if page["posts"] != nil || page["next_cursor"] != nil {
			t.Fatalf("%s sees the grid: %v", p.name, page)
		}
		for _, id := range all {
			w.wantPostShut(p, id, p.name+" on an older post")
		}
	}

	// Archived, removed, under review (three people's reports) and reported
	// by Vera: each is shut to Vera and left out of the grid and the figure.
	w.ok(o, http.MethodPost, "/v1/entries/"+archived+"/archive", map[string]any{})
	w.sql(`update entries set removed_at = now() where id = $1`, removed)
	for _, r := range reporters {
		w.report(r, "posts", reviewed)
	}
	w.report(v, "posts", reported)
	for _, id := range []string{archived, removed, reviewed, reported} {
		spinpostsWantPostHidden(w.feedWorld, v, id, "a shut older post")
	}
	if ids, posts := w.grid(v, o); !slices.Equal(ids, []string{plain}) || posts != 1 {
		t.Fatalf("Olive's page as Vera after: %v, Posts %v, want the plain post alone", ids, posts)
	}
	w.wantPostOpen(v, plain, "the plain older post")
	// Olive still sees her own under review post; the archived one opens to
	// her too.
	w.postPage(o, reviewed)
	w.postPage(o, archived)

	// A block either way shuts the plain post, even with the follow left in
	// place (a block deletes the follows, so the rows are written straight).
	for _, dir := range [][2]string{{o.id, v.id}, {v.id, o.id}} {
		w.sql(`insert into blocks (blocker_id, blocked_id, created_at) values ($1, $2, now())`, dir[0], dir[1])
		spinpostsWantPostHidden(w.feedWorld, v, plain, "the plain older post under a block")
		var follows int
		if err := w.pool.QueryRow(context.Background(), `select count(*) from follows where follower_id = $1 and followee_id = $2 and status = 'accepted'`,
			v.id, o.id).Scan(&follows); err != nil || follows != 1 {
			t.Fatalf("the follow under the block: %d %v", follows, err)
		}
		w.sql(`delete from blocks where blocker_id = $1 and blocked_id = $2`, dir[0], dir[1])
		w.wantPostOpen(v, plain, "the plain older post after the block")
	}
	// And through the app: Vera blocks Olive, which ends the follow.
	w.ok(v, http.MethodPost, "/v1/me/blocks", map[string]any{"user_id": o.id})
	if page := w.ok(v, http.MethodGet, "/v1/people/"+o.id, nil); page["relation"] != "blocked" || page["posts"] != nil {
		t.Fatalf("the blocked page: %v", page)
	}
	spinpostsWantPostHidden(w.feedWorld, v, plain, "after Vera blocks Olive")
}

// (e) The late window: before 8 PM the day in play is last night, so last
// night's post still needs the viewer's post for last night, and the night
// before is open. At 8 PM last night becomes an older day and opens.
func TestProfileDaysIntegration_BeforeEightLastNightStillWaits(t *testing.T) {
	w := newModWorld(t)
	a := w.person("pl2_alice", "Alice Ames")
	c := w.person("pl2_cara", "Cara Cole")
	b := w.person("pl2_bob", "Bob Brown")
	w.followAccepted(a, b)
	w.followAccepted(c, b)
	w.post(a, "2026-10-05")
	w.post(c, "2026-10-05")
	nightBefore := w.post(b, "2026-10-06")
	lastNight := w.post(b, "2026-10-07")
	// Cara spins for Oct 7 that evening and posts it late, the next day.
	seq := spinpostsSpinAt(w.feedWorld, c, "2026-10-07", 20, 40)

	// 3 PM on Oct 8: Oct 7 is in play for both.
	w.at("2026-10-08", 15, 0)
	for _, p := range []feedPerson{a, c} {
		if ids, posts := w.grid(p, b); !slices.Equal(ids, []string{nightBefore}) || posts != 1 {
			t.Fatalf("Bob's page as %s at 3 PM: %v, Posts %v, want the night before only", p.name, ids, posts)
		}
		w.wantPostOpen(p, nightBefore, "the night before at 3 PM")
		spinpostsWantPostHidden(w.feedWorld, p, lastNight, "last night at 3 PM")
	}

	// Cara posts last night's spin late: last night opens to her alone.
	spinpostsPostSpun(w.feedWorld, c, "2026-10-07", seq)
	if ids, posts := w.grid(c, b); !slices.Equal(ids, []string{lastNight, nightBefore}) || posts != 2 {
		t.Fatalf("Bob's page as Cara after her late post: %v, Posts %v", ids, posts)
	}
	w.wantPostOpen(c, lastNight, "last night after Cara's late post")
	spinpostsWantPostHidden(w.feedWorld, a, lastNight, "last night as Alice, who has not posted it")

	// 7:59 PM: still last night for Alice.
	w.at("2026-10-08", 19, 59)
	spinpostsWantPostHidden(w.feedWorld, a, lastNight, "last night at 7:59 PM")

	// 8 PM: Oct 8 is in play, and Oct 7 is an older day for Alice.
	w.at("2026-10-08", 20, 0)
	if ids, posts := w.grid(a, b); !slices.Equal(ids, []string{lastNight, nightBefore}) || posts != 2 {
		t.Fatalf("Bob's page as Alice at 8 PM: %v, Posts %v", ids, posts)
	}
	w.wantPostOpen(a, lastNight, "last night at 8 PM")
}

// A reply on the day in play's post still reaches only someone who can see
// that post: its push and its bell line wait for the target's own post that
// day, as the post page does. The comment is written straight in the
// database, as an older comment from before a move west would be.
func TestProfileDaysIntegration_AReplyOnTheDayInPlayWaitsForTheTargetsPost(t *testing.T) {
	w := newModWorld(t)
	o := w.person("pr2_olive", "Olive Owner")
	c := w.person("pr2_cara", "Cara Commenter")
	r := w.person("pr2_rob", "Rob Replier")
	w.followAccepted(c, o)
	w.followAccepted(r, o)
	w.post(c, "2026-10-05")
	const day = "2026-10-08"
	entry := w.post(o, day)
	w.post(r, day)

	var comment string
	if err := w.pool.QueryRow(context.Background(), `insert into post_comments (entry_id, user_id, body, created_at)
		values ($1, $2, 'Early', $3) returning id::text`, entry, c.id, w.clk.NowFor(c.id)).Scan(&comment); err != nil {
		t.Fatal(err)
	}
	answer := w.reply(r, entry, "Agreed", comment)["id"].(string)
	if got := w.pushTo(answer); !slices.Equal(got, []string{"comment:" + o.id}) {
		t.Fatalf("the reply's push before Cara posts: %v, want Olive only", got)
	}
	if got := w.bell(c); has(got, "reply:"+answer) {
		t.Fatalf("Cara's bell before she posts: %v", got)
	}

	w.post(c, day)
	if got := w.pushTo(answer); !slices.Equal(got, []string{"comment:" + o.id, "reply:" + c.id}) {
		t.Fatalf("the reply's push after Cara posts: %v, want Olive and Cara", got)
	}
	if got := w.bell(c); !has(got, "reply:"+answer) {
		t.Fatalf("Cara's bell after she posts: %v", got)
	}
}

// A zone further east never opens a friend's post of the day in play early.
// POST /v1/time-zone takes any zone at once, so the cut-off is the earlier
// of the viewer's day in play and the friend's, in the friend's stored zone,
// which the viewer cannot move. At 06:30 UTC on Nov 28 it is noon in
// Kolkata, where Nov 27 is still in play, and 8:30 PM in Kiritimati, where
// Nov 28 is.
func TestProfileDaysIntegration_AZoneFurtherEastDoesNotOpenTheDayInPlay(t *testing.T) {
	w := newModWorld(t)
	v := w.person("pz2_vera", "Vera Viewer")
	b := w.person("pz2_bob", "Bob Brown")
	w.followAccepted(v, b)
	const ist = "Asia/Kolkata"
	setZone := func(p feedPerson, zone string) {
		t.Helper()
		if got := w.ok(p, http.MethodPost, "/v1/time-zone", map[string]any{"time_zone": zone}); got["time_zone"] != zone {
			t.Fatalf("%s's zone: %v, want %s", p.name, got, zone)
		}
	}
	setZone(v, ist)
	setZone(b, ist)
	// spinAt makes p's spin for date at 8:30 PM in Kolkata.
	spinAt := func(p feedPerson, date string) int {
		t.Helper()
		w.clk.Set(localInstant(t, ist, date, 20, 30, 0))
		spun := w.ok(p, http.MethodPost, "/v1/spin", map[string]any{"for_date": date})
		return int(dig(t, spun, "today", "spin", "seq").(float64))
	}
	older := spinpostsPostSpun(w.feedWorld, b, "2026-11-26", spinAt(b, "2026-11-26"))["id"].(string)
	lastNight := spinpostsPostSpun(w.feedWorld, b, "2026-11-27", spinAt(b, "2026-11-27"))["id"].(string)
	// Vera spins for Nov 27 and leaves it for the next day.
	seq := spinAt(v, "2026-11-27")

	w.clk.Set(time.Date(2026, 11, 28, 6, 30, 0, 0, time.UTC))
	wantLastNightShut := func(label string) {
		t.Helper()
		if ids, posts := w.grid(v, b); !slices.Equal(ids, []string{older}) || posts != 1 {
			t.Fatalf("%s: Bob's page as Vera: %v, Posts %v, want the Nov 26 post only", label, ids, posts)
		}
		w.wantPostOpen(v, older, label+": the Nov 26 post")
		w.wantPostShut(v, lastNight, label+": the Nov 27 post")
	}
	wantLastNightShut("noon in Kolkata")
	for _, zone := range []string{"Pacific/Kiritimati", "Etc/GMT-14"} {
		setZone(v, zone)
		wantLastNightShut("Vera's zone " + zone)
	}

	// Back in Kolkata, Vera posts Nov 27 late: now it opens, and counts.
	setZone(v, ist)
	spinpostsPostSpun(w.feedWorld, v, "2026-11-27", seq)
	if ids, posts := w.grid(v, b); !slices.Equal(ids, []string{lastNight, older}) || posts != 2 {
		t.Fatalf("Bob's page as Vera after her post: %v, Posts %v", ids, posts)
	}
	w.wantPostOpen(v, lastNight, "the Nov 27 post after Vera's post")
}
