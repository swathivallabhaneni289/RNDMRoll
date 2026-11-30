package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/swathivallabhaneni289/RNDMRoll/internal/clock"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/user"
)

// The clock route may name another listed account by username, so a demo
// setup can set the clock of an account it is not logged in as. posted-days
// and reset stay on the caller and refuse a username.

// atRealTime fails unless p's Today reads real time, give or take 5 seconds.
func (r *spinRig) atRealTime(p spinPerson, who string) {
	r.t.Helper()
	now, err := time.Parse(time.RFC3339, r.today(p)["now"].(string))
	if err != nil {
		r.t.Fatalf("%s's now: %v", who, err)
	}
	if d := time.Since(now); d < -5*time.Second || d > 5*time.Second {
		r.t.Fatalf("%s's now is %v from real time, want within 5 seconds", who, d)
	}
}

func TestSpinTestTools_ClockMovesTheNamedListedAccount(t *testing.T) {
	r := newSpinRig(t, rigOptions{perUser: clock.NewPerUser(), toolEmails: []string{"setter@example.com", "friend@example.com"}})
	setter := r.person("setter@example.com", "setter_one")
	friend := r.person("friend@example.com", "friend_one")
	r.setZone(setter, "America/New_York")
	r.setZone(friend, "Asia/Kolkata")

	// The setter moves the friend's clock. The answer is the friend's.
	rec := r.call(http.MethodPost, "/v1/test/clock", setter.token, map[string]any{"username": "friend_one", "now": "2031-03-04T15:00:00Z"})
	if rec.Code != http.StatusOK {
		t.Fatalf("clock by username: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["shifted"] != true || !strings.HasPrefix(body["now"].(string), "2031-03-04T15:00:") || len(body) != 2 {
		t.Fatalf("clock answer: %v", body)
	}
	if now := r.today(friend)["now"].(string); !strings.HasPrefix(now, "2031-03-04T15:00:") {
		t.Fatalf("friend's now = %s, want 2031-03-04T15:00", now)
	}
	// The setter's own clock did not move.
	r.atRealTime(setter, "setter")

	// A local time is read in the named account's zone, not the caller's:
	// 19:59:30 in Kolkata is 14:29:30Z. The name is matched ignoring case.
	rec = r.call(http.MethodPost, "/v1/test/clock", setter.token, map[string]any{"username": "Friend_ONE", "local": "2026-10-07T19:59:30"})
	if rec.Code != http.StatusOK {
		t.Fatalf("local by username: %d %s", rec.Code, rec.Body.String())
	}
	if now := decodeBody(t, rec)["now"].(string); !strings.HasPrefix(now, "2026-10-07T14:29:3") {
		t.Fatalf("19:59:30 Kolkata is 14:29:30Z, got %s", now)
	}
	if today := r.today(friend); today["local_date"] != "2026-10-07" || !strings.HasPrefix(today["now"].(string), "2026-10-07T14:29:3") {
		t.Fatalf("friend's today: %v %v", today["local_date"], today["now"])
	}
	r.atRealTime(setter, "setter")

	// A reset by username returns only the friend to real time: the setter's
	// own shifted clock stays shifted.
	if rec := r.call(http.MethodPost, "/v1/test/clock", setter.token, map[string]any{"now": "2030-01-02T03:04:05Z"}); rec.Code != http.StatusOK {
		t.Fatalf("setter's own clock: %d %s", rec.Code, rec.Body.String())
	}
	rec = r.call(http.MethodPost, "/v1/test/clock", setter.token, map[string]any{"username": "friend_one", "reset": true})
	body = decodeBody(t, rec)
	if rec.Code != http.StatusOK || body["shifted"] != false {
		t.Fatalf("reset by username: %d %v", rec.Code, body)
	}
	r.atRealTime(friend, "friend")
	if now := r.today(setter)["now"].(string); !strings.HasPrefix(now, "2030-01-02T03:04:") {
		t.Fatalf("the setter's clock moved with the friend's reset: %s", now)
	}

	// A body without a username still acts on the caller, and naming
	// yourself is the same as not naming anyone.
	rec = r.call(http.MethodPost, "/v1/test/clock", setter.token, map[string]any{"username": "setter_one", "reset": true})
	if rec.Code != http.StatusOK || decodeBody(t, rec)["shifted"] != false {
		t.Fatalf("reset of self by username: %d %s", rec.Code, rec.Body.String())
	}
	r.atRealTime(setter, "setter")

	// The usual body rules still apply to the named account.
	assertFieldError(t, r.call(http.MethodPost, "/v1/test/clock", setter.token, map[string]any{"username": "friend_one"}), "now")
	assertFieldError(t, r.call(http.MethodPost, "/v1/test/clock", setter.token, map[string]any{"username": "friend_one", "reset": false}), "reset")
	assertFieldError(t, r.call(http.MethodPost, "/v1/test/clock", setter.token, map[string]any{"username": "friend_one", "now": "soon"}), "now")
	r.atRealTime(friend, "friend")
}

func TestSpinTestTools_ClockRefusesANameThatIsNotAllowed(t *testing.T) {
	r := newSpinRig(t, rigOptions{perUser: clock.NewPerUser(), toolEmails: []string{"setter@example.com"}})
	setter := r.person("setter@example.com", "setter_two")
	outsider := r.person("outsider@example.com", "outsider_two") // exists, not listed
	r.setZone(setter, "America/New_York")
	r.setZone(outsider, "America/New_York")

	absent := func(username any, extra map[string]any) string {
		t.Helper()
		reqBody := map[string]any{"username": username}
		for k, v := range extra {
			reqBody[k] = v
		}
		rec := r.call(http.MethodPost, "/v1/test/clock", setter.token, reqBody)
		wantCode(t, rec, http.StatusNotFound, "not_found")
		return rec.Body.String()
	}

	unlisted := absent("outsider_two", map[string]any{"now": "2031-03-04T15:00:00Z"})
	unknown := absent("nobody_here", map[string]any{"now": "2031-03-04T15:00:00Z"})
	// The two answers are the same bytes, so a caller cannot tell an
	// account that exists from one that does not.
	if unlisted != unknown {
		t.Fatalf("unlisted answer %q differs from unknown answer %q", unlisted, unknown)
	}
	// The route that does not exist answers the same way.
	if rec := r.call(http.MethodPost, "/v1/test/nothing", setter.token, map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("an absent route: %d", rec.Code)
	}

	// An empty name, a name with a leading @ and a name that is not allowed
	// with a bad body all get the same 404: the name is checked first.
	if got := absent("", map[string]any{"reset": true}); got != unknown {
		t.Fatalf("empty name answer %q, want %q", got, unknown)
	}
	if got := absent("   ", map[string]any{"reset": true}); got != unknown {
		t.Fatalf("blank name answer %q, want %q", got, unknown)
	}
	if got := absent("@outsider_two", map[string]any{"reset": true}); got != unknown {
		t.Fatalf("@ name answer %q, want %q", got, unknown)
	}
	if got := absent("outsider_two", map[string]any{"reset": true, "now": "2031-03-04T15:00:00Z"}); got != unknown {
		t.Fatalf("bad body with an unlisted name: %q, want %q", got, unknown)
	}
	if got := absent("nobody_here", nil); got != unknown {
		t.Fatalf("no shape with an unknown name: %q, want %q", got, unknown)
	}

	// A username that is not a string is a malformed body, as on every route.
	if rec := r.call(http.MethodPost, "/v1/test/clock", setter.token, map[string]any{"username": 7, "reset": true}); rec.Code != http.StatusBadRequest {
		t.Fatalf("a number for username: %d %s", rec.Code, rec.Body.String())
	}

	// Nobody's clock moved.
	r.atRealTime(outsider, "outsider")
	r.atRealTime(setter, "setter")
}

func TestSpinTestTools_ClockByNameIsRefusedForACallerNotListed(t *testing.T) {
	r := newSpinRig(t, rigOptions{perUser: clock.NewPerUser(), toolEmails: []string{"target@example.com"}})
	target := r.person("target@example.com", "target_three")
	caller := r.person("caller@example.com", "caller_three") // not listed
	r.setZone(target, "America/New_York")
	r.setZone(caller, "America/New_York")

	for _, body := range []map[string]any{
		{"username": "target_three", "now": "2031-03-04T15:00:00Z"},
		{"username": "target_three", "reset": true},
		{"username": "caller_three", "reset": true},
	} {
		wantCode(t, r.call(http.MethodPost, "/v1/test/clock", caller.token, body), http.StatusNotFound, "not_found")
	}
	r.atRealTime(target, "target")
	r.atRealTime(caller, "caller")
}

// failingNames is a user lookup whose store is down.
type failingNames struct{}

func (failingNames) GetByUsernameCI(context.Context, string) (*user.User, error) {
	return nil, errors.New("store down")
}

func TestSpinTestTools_NamedAccountFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tools := NewSpinTestTools(true, nil, clock.NewPerUser(), []string{"lone@example.com"})
	if tools.users != nil {
		t.Fatal("NewSpinTestTools set the user lookup; NewServer is meant to")
	}
	call := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/test/clock", nil)
		if id, ok := tools.namedAccount(c, "anyone"); ok || id != "" {
			t.Fatalf("namedAccount = %q, %v, want a refusal", id, ok)
		}
		return rec
	}

	// No lookup: 404, as if the route were absent.
	wantCode(t, call(), http.StatusNotFound, "not_found")

	// A lookup that fails answers 500, which says nothing about the account.
	tools.users = failingNames{}
	wantCode(t, call(), http.StatusInternalServerError, string(CodeServerError))
}

func TestSpinTestTools_PostedDaysAndResetRefuseAUsername(t *testing.T) {
	r := newSpinRig(t, rigOptions{toolEmails: []string{"own@example.com", "pal@example.com"}})
	own := r.person("own@example.com", "own_five")
	pal := r.person("pal@example.com", "pal_five")
	const ny = "America/New_York"
	r.setZone(own, ny)
	r.setZone(pal, ny)
	r.clockAt(ny, "2026-10-07", 20, 30, 0)
	if rec := r.call(http.MethodPost, "/v1/spin", own.token, nil); rec.Code != http.StatusCreated {
		t.Fatalf("own spin: %d %s", rec.Code, rec.Body.String())
	}
	if rec := r.call(http.MethodPost, "/v1/spin", pal.token, nil); rec.Code != http.StatusCreated {
		t.Fatalf("pal spin: %d %s", rec.Code, rec.Body.String())
	}

	// Refused, whether the name is someone else's, the caller's own or empty:
	// these routes act on the caller only, and an ignored name would act on
	// the caller by mistake.
	for _, name := range []string{"pal_five", "own_five", ""} {
		assertFieldError(t, r.call(http.MethodPost, "/v1/test/reset", own.token, map[string]any{"username": name}), "username")
		assertFieldError(t, r.call(http.MethodPost, "/v1/test/posted-days", own.token, map[string]any{"username": name, "dates": []string{"2026-10-05"}}), "username")
	}

	// Nothing changed for either account.
	for _, p := range []spinPerson{own, pal} {
		today := r.today(p)
		if today["spin"] == nil || dig(t, today, "week", "posted") != float64(0) {
			t.Fatalf("a refused call changed %s: spin %v week %v", p.email, today["spin"], today["week"])
		}
	}

	// Without a name (or with a null one) both still work on the caller.
	if rec := r.call(http.MethodPost, "/v1/test/posted-days", own.token, map[string]any{"username": nil, "dates": []string{"2026-10-05"}}); rec.Code != http.StatusOK {
		t.Fatalf("posted-days without a name: %d %s", rec.Code, rec.Body.String())
	}
	if rec := r.call(http.MethodPost, "/v1/test/reset", own.token, nil); rec.Code != http.StatusOK {
		t.Fatalf("reset without a body: %d %s", rec.Code, rec.Body.String())
	}
	if today := r.today(own); today["spin"] != nil {
		t.Fatalf("own's spin survived a reset: %v", today["spin"])
	}
	if today := r.today(pal); today["spin"] == nil {
		t.Fatal("the caller's reset cleared the pal's spin")
	}
}
