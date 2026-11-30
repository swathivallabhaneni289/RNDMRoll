package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/swathivallabhaneni289/RNDMRoll/internal/clock"
)

// TestSpinTestToolsIntegration_ClockByUsernameOverPostgres names an account
// on the clock route against the real database: the username is found
// through the Postgres lookup (ignoring case), only a listed account may be
// named, and only that account's clock moves.
func TestSpinTestToolsIntegration_ClockByUsernameOverPostgres(t *testing.T) {
	pool := requireIntegrationPool(t)
	const setterEmail = "int-tools-setter@example.com"
	const friendEmail = "int-tools-friend@example.com"
	const ny = "America/New_York"

	server := buildIntegrationServerWith(t, pool, integrationOptions{
		clock: clock.NewPerUser(), toolEmails: []string{setterEmail, friendEmail},
	})
	engine := server.Engine()

	const password = "Correct-horse-battery-staple1"
	setter := integrationOnboardAccount(t, engine, setterEmail, password, "Setter Person", "tools_setter")
	friend := integrationOnboardAccount(t, engine, friendEmail, password, "Friend Person", "tools_friend")
	outsider := integrationOnboardAccount(t, engine, "int-tools-outsider@example.com", password, "Outsider Person", "tools_outsider")

	do := func(token string, body any) (int, map[string]any, string) {
		t.Helper()
		rec := integrationDo(t, engine, http.MethodPost, "/v1/test/clock", token, body)
		return rec.Code, decodeBody(t, rec), rec.Body.String()
	}
	nowOf := func(token string) string {
		t.Helper()
		rec := integrationDo(t, engine, http.MethodGet, "/v1/today", token, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("today: %d %s", rec.Code, rec.Body.String())
		}
		return decodeBody(t, rec)["now"].(string)
	}
	atRealTime := func(token, who string) {
		t.Helper()
		now, err := time.Parse(time.RFC3339, nowOf(token))
		if err != nil {
			t.Fatalf("%s's now: %v", who, err)
		}
		if d := time.Since(now); d < -5*time.Second || d > 5*time.Second {
			t.Fatalf("%s's now is %v from real time", who, d)
		}
	}
	for _, token := range []string{setter.AccessToken, friend.AccessToken, outsider.AccessToken} {
		if rec := integrationDo(t, engine, http.MethodPost, "/v1/time-zone", token, map[string]any{"time_zone": ny}); rec.Code != http.StatusOK {
			t.Fatalf("time zone: %d %s", rec.Code, rec.Body.String())
		}
	}

	// The setter moves the friend's clock by username, in another case.
	code, body, raw := do(setter.AccessToken, map[string]any{"username": "TOOLS_Friend", "local": "2026-10-07T19:59:30"})
	if code != http.StatusOK || body["shifted"] != true || !strings.HasPrefix(body["now"].(string), "2026-10-07T23:59:3") {
		t.Fatalf("clock by username: %d %s", code, raw)
	}
	if now := nowOf(friend.AccessToken); !strings.HasPrefix(now, "2026-10-07T23:59:3") {
		t.Fatalf("friend's now = %s", now)
	}
	atRealTime(setter.AccessToken, "setter")

	// An existing account that is not listed and a name nobody holds get
	// the same 404, and nobody else's clock moves.
	code, _, unlisted := do(setter.AccessToken, map[string]any{"username": "tools_outsider", "now": "2031-03-04T15:00:00Z"})
	if code != http.StatusNotFound {
		t.Fatalf("unlisted name: %d %s", code, unlisted)
	}
	code, _, unknown := do(setter.AccessToken, map[string]any{"username": "tools_nobody", "now": "2031-03-04T15:00:00Z"})
	if code != http.StatusNotFound || unknown != unlisted {
		t.Fatalf("unknown name: %d %s, want the unlisted answer %s", code, unknown, unlisted)
	}
	atRealTime(outsider.AccessToken, "outsider")

	// The account that is not listed cannot name a listed one either.
	if code, _, raw := do(outsider.AccessToken, map[string]any{"username": "tools_setter", "reset": true}); code != http.StatusNotFound {
		t.Fatalf("unlisted caller: %d %s", code, raw)
	}

	// A reset by username returns the friend to real time.
	code, body, raw = do(setter.AccessToken, map[string]any{"username": "tools_friend", "reset": true})
	if code != http.StatusOK || body["shifted"] != false {
		t.Fatalf("reset by username: %d %s", code, raw)
	}
	atRealTime(friend.AccessToken, "friend")
}
