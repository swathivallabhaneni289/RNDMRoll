package httpapi

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// gridIDs are the entry ids of a person page's grid, in order; nil when the
// page carries no grid.
func gridIDs(t *testing.T, page map[string]any) []string {
	t.Helper()
	if page["posts"] == nil {
		return nil
	}
	ids := []string{}
	for _, item := range page["posts"].([]any) {
		ids = append(ids, item.(map[string]any)["entry_id"].(string))
	}
	return ids
}

// The head for anyone, the grid for an accepted follower. Since 2026-11-28
// the grid holds every older post, also on a day the follower skipped
// (developer: "Their profiles should be visible all the times"), and the
// Posts figure is its length.
func TestPersonIntegration_HeadForAnyoneGridForAFollower(t *testing.T) {
	w := newFeedWorld(t)
	a := w.person("pp_alice", "Alice Ames")
	b := w.person("pp_bob", "Bob Brown")

	b1 := w.post(b, "2026-10-06")
	b2 := w.post(b, "2026-10-07")
	b3 := w.post(b, "2026-10-08")
	w.post(a, "2026-10-06")
	w.skip(a, "2026-10-07")
	w.post(a, "2026-10-08")

	// A stranger sees the head only.
	page := w.ok(a, http.MethodGet, "/v1/people/"+b.id, nil)
	if page["relation"] != "none" || page["follows_you"] != false || page["posts"] != nil || page["next_cursor"] != nil {
		t.Fatalf("stranger: %v", page)
	}
	if dig(t, page, "person", "username") != "pp_bob" || dig(t, page, "stats", "spins") != float64(3) ||
		dig(t, page, "stats", "followers") != float64(0) {
		t.Fatalf("head: %v", page)
	}

	// A pending request is still the head only.
	w.follow(a, b)
	page = w.ok(a, http.MethodGet, "/v1/people/"+b.id, nil)
	if page["relation"] != "requested" || page["posts"] != nil {
		t.Fatalf("requested: %v", page)
	}
	if got := w.ok(b, http.MethodGet, "/v1/people/"+a.id, nil); got["follows_you"] != false {
		t.Fatalf("a pending request is not a follow: %v", got)
	}
	w.ok(a, http.MethodPost, "/v1/follows/"+b.id+"/unfollow", map[string]any{})

	// An accepted follower sees every post, newest first: Oct 6 and 7 are
	// before the day in play (Oct 8, after 8 PM), Oct 7 a day A skipped, and
	// A posted Oct 8.
	w.followAccepted(a, b)
	page = w.ok(a, http.MethodGet, "/v1/people/"+b.id, nil)
	if ids := gridIDs(t, page); len(ids) != 3 || ids[0] != b3 || ids[1] != b2 || ids[2] != b1 {
		t.Fatalf("grid: %v, want %s %s %s (b2 is a day A skipped, before the day in play)", ids, b3, b2, b1)
	}
	if dig(t, page, "stats", "followers") != float64(1) || dig(t, page, "stats", "posts") != float64(3) {
		t.Fatalf("figures: %v", page)
	}
	first := page["posts"].([]any)[0].(map[string]any)
	if first["photo_url"] == "" || first["photo_count"] != float64(1) || first["title"] == "" {
		t.Fatalf("tile: %v", first)
	}

	// Pages: one at a time, the cursor places the last tile.
	page = w.ok(a, http.MethodGet, "/v1/people/"+b.id+"?limit=1", nil)
	cursor, _ := page["next_cursor"].(string)
	if ids := gridIDs(t, page); len(ids) != 1 || ids[0] != b3 || cursor == "" {
		t.Fatalf("page 1: %v", page)
	}
	page = w.ok(a, http.MethodGet, "/v1/people/"+b.id+"?limit=1&cursor="+url.QueryEscape(cursor), nil)
	cursor, _ = page["next_cursor"].(string)
	if ids := gridIDs(t, page); len(ids) != 1 || ids[0] != b2 || cursor == "" {
		t.Fatalf("page 2: %v", page)
	}
	page = w.ok(a, http.MethodGet, "/v1/people/"+b.id+"?limit=1&cursor="+url.QueryEscape(cursor), nil)
	if ids := gridIDs(t, page); len(ids) != 1 || ids[0] != b1 || page["next_cursor"] != nil {
		t.Fatalf("page 3: %v", page)
	}
	w.call(a, http.MethodGet, "/v1/people/"+b.id+"?limit=0", nil, http.StatusBadRequest)
	// A made-up cursor, an empty one and an entry id (the old cursor) are refused.
	for _, bad := range []string{"nope", "", b3} {
		if got := w.call(a, http.MethodGet, "/v1/people/"+b.id+"?cursor="+bad, nil, http.StatusBadRequest); got["field"] != "cursor" {
			t.Fatalf("cursor %q: %v", bad, got)
		}
	}

	// An archived post leaves the grid and the figure.
	w.ok(b, http.MethodPost, "/v1/entries/"+b3+"/archive", map[string]any{})
	page = w.ok(a, http.MethodGet, "/v1/people/"+b.id, nil)
	if ids := gridIDs(t, page); len(ids) != 2 || ids[0] != b2 || ids[1] != b1 || dig(t, page, "stats", "posts") != float64(2) {
		t.Fatalf("archived: %v", page)
	}

	// Yourself, an unknown id and a block by them are all 404; the one who
	// blocked sees the empty blocked page (person_block_integration_test.go).
	w.call(a, http.MethodGet, "/v1/people/"+a.id, nil, http.StatusNotFound)
	w.call(a, http.MethodGet, "/v1/people/00000000-0000-0000-0000-000000000001", nil, http.StatusNotFound)
	w.call(a, http.MethodGet, "/v1/people/not-an-id", nil, http.StatusNotFound)
	w.ok(b, http.MethodPost, "/v1/me/blocks", map[string]any{"user_id": a.id})
	w.call(a, http.MethodGet, "/v1/people/"+b.id, nil, http.StatusNotFound)
	if got := w.ok(b, http.MethodGet, "/v1/people/"+a.id, nil); got["relation"] != "blocked" {
		t.Fatalf("the blocker's view: %v", got)
	}

	// The fixed routes beside it still answer.
	w.ok(a, http.MethodGet, "/v1/people/search?q=pp", nil)
}

// The next page of the grid starts from the last tile's date, not from the
// tile itself: when that post is deleted before the next page is read, the
// rest of the grid still comes (it used to come back empty, which ended the
// paging).
func TestPersonIntegration_NextPageAfterTheLastTileIsDeleted(t *testing.T) {
	w := newFeedWorld(t)
	a := w.person("pd_alice", "Alice Ames")
	b := w.person("pd_bob", "Bob Brown")
	w.followAccepted(a, b)
	b1 := w.post(b, "2026-10-06")
	b2 := w.post(b, "2026-10-07")
	b3 := w.post(b, "2026-10-08")
	for _, day := range []string{"2026-10-06", "2026-10-07", "2026-10-08"} {
		w.post(a, day)
	}

	page := w.ok(a, http.MethodGet, "/v1/people/"+b.id+"?limit=1", nil)
	cursor, _ := page["next_cursor"].(string)
	if ids := gridIDs(t, page); len(ids) != 1 || ids[0] != b3 || cursor == "" {
		t.Fatalf("page 1: %v", page)
	}
	w.ok(b, http.MethodPost, "/v1/entries/"+b3+"/delete", map[string]any{})
	page = w.ok(a, http.MethodGet, "/v1/people/"+b.id+"?limit=2&cursor="+url.QueryEscape(cursor), nil)
	if ids := gridIDs(t, page); len(ids) != 2 || ids[0] != b2 || ids[1] != b1 || page["next_cursor"] != nil {
		t.Fatalf("page 2 after the last tile was deleted: %v", page)
	}
}

func TestPersonIntegration_MuteTakesPostsOffTheBoardOnly(t *testing.T) {
	w := newFeedWorld(t)
	a := w.person("pm_alice", "Alice Ames")
	b := w.person("pm_bob", "Bob Brown")
	w.followAccepted(a, b)
	const day = "2026-10-08"
	bEntry := w.post(b, day)
	w.post(a, day)

	if ids := cardIDs(t, w.board(a, "")); !has(ids, bEntry) {
		t.Fatalf("before mute: %v", ids)
	}
	if got := w.ok(a, http.MethodPost, "/v1/people/"+b.id+"/mute", map[string]any{}); got["muted"] != true {
		t.Fatalf("mute: %v", got)
	}
	w.ok(a, http.MethodPost, "/v1/people/"+b.id+"/mute", map[string]any{})
	if ids := cardIDs(t, w.board(a, "")); has(ids, bEntry) {
		t.Fatalf("muted still on the Board: %v", ids)
	}
	// The person page and the post itself still open; the page says muted.
	page := w.ok(a, http.MethodGet, "/v1/people/"+b.id, nil)
	if page["muted"] != true || len(gridIDs(t, page)) != 1 {
		t.Fatalf("person page while muted: %v", page)
	}
	w.ok(a, http.MethodGet, "/v1/posts/"+bEntry, nil)
	// B is never told: B's view of A says nothing.
	if got := w.ok(b, http.MethodGet, "/v1/people/"+a.id, nil); got["muted"] != false {
		t.Fatalf("b sees a mute: %v", got)
	}

	if got := w.ok(a, http.MethodPost, "/v1/people/"+b.id+"/unmute", map[string]any{}); got["muted"] != false {
		t.Fatalf("unmute: %v", got)
	}
	if ids := cardIDs(t, w.board(a, "")); !has(ids, bEntry) {
		t.Fatalf("after unmute: %v", ids)
	}
	w.call(a, http.MethodPost, "/v1/people/"+a.id+"/mute", map[string]any{}, http.StatusNotFound)
}

func TestPersonIntegration_Report(t *testing.T) {
	w := newFeedWorld(t)
	a := w.person("pr_alice", "Alice Ames")
	b := w.person("pr_bob", "Bob Brown")

	w.ok(a, http.MethodPost, "/v1/people/"+b.id+"/report", map[string]any{"reason": "spam"})
	// A second report replaces the reason.
	w.ok(a, http.MethodPost, "/v1/people/"+b.id+"/report", map[string]any{"reason": "harassment"})
	w.call(a, http.MethodPost, "/v1/people/"+b.id+"/report", map[string]any{"reason": "nope"}, http.StatusBadRequest)
	w.call(a, http.MethodPost, "/v1/people/"+b.id+"/report", map[string]any{}, http.StatusBadRequest)
	w.call(a, http.MethodPost, "/v1/people/"+a.id+"/report", map[string]any{"reason": "spam"}, http.StatusNotFound)
	w.ok(b, http.MethodPost, "/v1/me/blocks", map[string]any{"user_id": a.id})
	w.call(a, http.MethodPost, "/v1/people/"+b.id+"/report", map[string]any{"reason": "spam"}, http.StatusNotFound)
}

func TestPersonIntegration_BioForAnyoneWhoCanOpenThePage(t *testing.T) {
	w := newFeedWorld(t)
	a := w.person("pb_alice", "Alice Ames")
	b := w.person("pb_bob", "Bob Brown")
	bPhoto := "avatars/" + b.id + "/" + fakeAvatarKeyName
	w.ok(b, http.MethodPatch, "/v1/me", map[string]any{"bio": "Spins on Sundays.", "avatar_key": bPhoto})

	// The page is read directly: the feed guard forbids "bio", and this is
	// the one route that sends it, to a stranger too, like Instagram.
	rec := integrationDo(t, w.engine, http.MethodGet, "/v1/people/"+b.id, a.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("page: %d %s", rec.Code, rec.Body.String())
	}
	page := decodeBody(t, rec)
	if page["bio"] != "Spins on Sundays." || page["posts"] != nil {
		t.Fatalf("stranger sees the bio and no grid: %v", page)
	}
	for _, bad := range []string{`"email"`, `"birthday"`, `"password_hash"`, `"avatar_url"`, `"avatar_key"`, `"storage_key"`} {
		if strings.Contains(rec.Body.String(), bad) {
			t.Fatalf("page carries %s: %s", bad, rec.Body.String())
		}
	}
	// The profile photo is its signed link, never the key.
	wantSignedPhotoLinks(t, "the page", page)
	if got := dig(t, page, "person", "photo_url"); got != fakePhotoLink(bPhoto) || strings.Count(rec.Body.String(), bPhoto) != 1 {
		t.Fatalf("the page's photo: %v, want %s", got, fakePhotoLink(bPhoto))
	}
	// No bio: the key is left out.
	if got := w.ok(b, http.MethodGet, "/v1/people/"+a.id, nil); got["bio"] != nil {
		t.Fatalf("empty bio: %v", got)
	}
}

func TestPersonIntegration_PostsFigureAndListsForAFollower(t *testing.T) {
	w := newFeedWorld(t)
	a := w.person("pl_alice", "Alice Ames")
	b := w.person("pl_bob", "Bob Brown")
	c := w.person("pl_cara", "Cara Cole")
	d := w.person("pl_dan", "Dan Dorn")
	w.post(b, "2026-10-07")
	archived := w.post(b, "2026-10-08")
	w.ok(b, http.MethodPost, "/v1/entries/"+archived+"/archive", map[string]any{})
	w.followAccepted(c, b)
	w.followAccepted(b, d)

	// The Posts figure is there for a stranger too; archived posts are left out.
	page := w.ok(a, http.MethodGet, "/v1/people/"+b.id, nil)
	if dig(t, page, "stats", "posts") != float64(1) {
		t.Fatalf("posts: %v", page)
	}
	// The lists are for an accepted follower only.
	w.call(a, http.MethodGet, "/v1/people/"+b.id+"/followers", nil, http.StatusNotFound)
	w.follow(a, b)
	w.call(a, http.MethodGet, "/v1/people/"+b.id+"/following", nil, http.StatusNotFound)
	w.ok(a, http.MethodPost, "/v1/follows/"+b.id+"/unfollow", map[string]any{})
	w.followAccepted(a, b)

	if got := usernames(t, w.ok(a, http.MethodGet, "/v1/people/"+b.id+"/followers", nil)["people"]); len(got) != 2 || !has(got, "pl_cara") || !has(got, "pl_alice") {
		t.Fatalf("followers: %v", got)
	}
	if got := usernames(t, w.ok(a, http.MethodGet, "/v1/people/"+b.id+"/following", nil)["people"]); len(got) != 1 || got[0] != "pl_dan" {
		t.Fatalf("following: %v", got)
	}
	// Someone with a block with the viewer is left out of the lists.
	w.ok(d, http.MethodPost, "/v1/me/blocks", map[string]any{"user_id": a.id})
	if got := usernames(t, w.ok(a, http.MethodGet, "/v1/people/"+b.id+"/following", nil)["people"]); len(got) != 0 {
		t.Fatalf("blocked left out: %v", got)
	}
	w.call(a, http.MethodGet, "/v1/people/"+a.id+"/followers", nil, http.StatusNotFound)
}
