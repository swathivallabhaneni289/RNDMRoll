// Package httpapi (this file): assembles every Phase 1 handler into one
// route tree. This is the only file that constructs a gin.Engine; every
// wave 4 handler plan (01-08 through 01-11) owns only its own Register
// method, exactly so this assembly could be deferred to a single plan
// without creating file conflicts across the parallel wave.
package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/swathivallabhaneni289/RNDMRoll/internal/middleware"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/user"
)

// Deps bundles every dependency NewServer needs to assemble the full route
// tree: the handlers, the user repository (for RequireUser's own lookup at
// the signed-in group boundary), the JWT signing secret (for RequireAuth),
// and a logger shared by the two cross-cutting middlewares.
type Deps struct {
	Auth     *AuthHandler
	Profile  *ProfileHandler
	Username *UsernameHandler

	// Account is the signed-in person's account routes (change password). It
	// is registered only when it is not nil, so a builder that does not set it
	// serves everything else unchanged.
	Account *AccountHandler

	// Spin and Wheel are the daily spin routes. TestTools is the test-only
	// clock and pretend-day routes: it is non-nil only when the server was
	// started in test mode with the tools switched on, and its routes are
	// registered only then. Each is registered only when it is not nil.
	// NewServer gives TestTools Users, so its clock route can find an account
	// named by username.
	Spin      *SpinHandler
	Wheel     *WheelHandler
	TestTools *SpinTestTools

	// Entry is the daily entry routes: the photo upload ticket, post, read,
	// edit and delete of an entry, and the skip. It is registered only when it
	// is not nil. When both Entry and Spin are set, NewServer gives the spin
	// handler the entry photo store's link builder, so every Today carries the
	// cover photo's link.
	Entry *EntryHandler

	// Diary is GET /diary and GET /me/summary. Registered only when not nil.
	Diary *DiaryHandler

	// Follow is the follows, blocks and notification settings routes; Board
	// is the Board, posts, reactions and comments; Notifications is the
	// bell. Each is registered only when not nil. Every follow is a request
	// (no public accounts since 2026-10-16), so nothing runs on a switch.
	Follow        *FollowHandler
	Board         *BoardHandler
	Notifications *NotificationsHandler
	// Admin is the admin web page at /admin; nil (no ADMIN_EMAILS) mounts
	// nothing. NewServer gives it the Log in's per-account limit.
	Admin *AdminHandler
	// PasswordReset is Forgot password (public); nil mounts nothing.
	PasswordReset *PasswordResetHandler
	// SignupCode finishes a sign-up with the code it emailed (developer,
	// 2026-11-24): POST /auth/signup stores each sign-up through it, and it
	// serves POST /auth/signup/verify and /auth/signup/resend (public). nil
	// mounts nothing, and sign-up then answers 500 rather than make an
	// account without its code.
	SignupCode *SignupCodeHandler
	// PushTokens is POST and DELETE /me/push-tokens; nil mounts nothing.
	PushTokens *PushTokenHandler
	// SecondLooks is POST /removals/:id/second-look, the owner asking for a
	// second look at what an admin removed; nil mounts nothing.
	SecondLooks *SecondLookHandler
	// DeleteAccount is POST /me/delete; nil mounts nothing. Its store is also
	// the one log in cancels a deletion with, inside the grace period.
	DeleteAccount *DeleteAccountHandler
	// DeepLinkScheme is the app's link scheme for the invite page's button
	// ("rndmroll" when empty).
	DeepLinkScheme string

	// PhotoLink signs the link of a stored profile photo key
	// (storage.EntryPhotoStore.Link: one bucket holds every photo, so it
	// signs post photos too). NewServer hands it to the profile, log in,
	// change password, follows, the Board, the person page and the bell; nil
	// sends their profile photos as null. The diary's
	// comment writers and the admin page are not given it: they sign
	// profile photos with the entry photo store's Link, the function cmd/api
	// sets PhotoLink to. Who may see whom is decided first, as before.
	PhotoLink func(string) string

	Users     user.Repository
	JWTSecret []byte
	Logger    *slog.Logger
}

// Server wraps the assembled gin.Engine mounting every route.
type Server struct {
	engine *gin.Engine
}

// NewServer builds the full route tree once, at construction time, not on
// every Engine() call.
//
// No proxy is trusted (SetTrustedProxies(nil)): a client address is always
// the socket address, so a spoofed X-Forwarded-For cannot dodge a per-IP
// limit. Real proxy trust is a launch item.
//
// Route layout:
//   - GET /healthz: no middleware beyond Recovery/RequestLogger, no
//     database call, so a liveness probe stays green during a database
//     blip rather than cascading a restart (T-01-SRV-07).
//   - /v1: BodyLimit is the FIRST thing registered here (gin applies Use
//     only to routes added later), so every route below, public or signed
//     in, refuses a body over 16 KB. AuthHandler mounts directly on it and
//     writes its own "/auth/..." route strings (POST /auth/signup,
//     POST /auth/login, etc.).
//   - /v1 (public subgroup): the username suggest and availability checks,
//     and sign-up's verify and resend when Deps carries a
//     SignupCodeHandler. The sign-up pages call them before any account
//     exists, so they need no token; they are limited per IP instead.
//   - /v1 (signed-in subgroup, `authed`): RequireAuth (a valid token) then
//     RequireUser (the account row still exists, else 401 token_invalid) are
//     applied at this group -- not per route -- so ProfileHandler inherits
//     both by construction, and so does any future route mounted here
//     (T-01-SRV-03). There is no verified check: sign-up now makes an
//     account only with the code it emailed, but the accounts made before
//     that (2026-11-24) were never checked.
//     The change-password route (POST /me/password) is mounted on this group
//     when Deps carries an AccountHandler, and delete account
//     (POST /me/delete) when it carries a DeleteAccountHandler. The daily spin routes (time zone,
//     Today, spin, bonus spin, wheel) are mounted on this group when Deps
//     carries them; so are the test-only clock and pretend-day routes, which
//     exist only when the server was started in test mode (see
//     SpinTestTools). The entry routes (photo ticket, post, read, edit,
//     delete, skip) are mounted on this group when Deps carries an
//     EntryHandler, and then the spin handler is given that handler's photo
//     links so Today's entry summary has a link and never a key. The
//     handlers named at Deps.PhotoLink are given it the same way. The diary
//     and the admin page sign profile photos with the entry photo store
//     instead. Either way a profile photo never leaves as a bare key.
func NewServer(deps Deps) *Server {
	engine := gin.New()
	// A nil list is valid and never errors; handle the error anyway.
	if err := engine.SetTrustedProxies(nil); err != nil {
		panic("httpapi: SetTrustedProxies(nil): " + err.Error())
	}
	engine.Use(middleware.Recovery(deps.Logger), middleware.RequestLogger(deps.Logger))

	engine.GET("/healthz", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	if deps.Admin != nil {
		// The admin page's log in counts tries at an account together with
		// the app's Log in: one share per address and account for both.
		deps.Admin.accountLimit = deps.Auth.accountLimit
		deps.Admin.Register(engine)
	}
	RegisterInvite(engine, deps.DeepLinkScheme)

	if deps.DeleteAccount != nil {
		deps.Auth.deletions = deps.DeleteAccount.deletions
	}
	if deps.SignupCode != nil {
		// Sign-up stores its sign-ups through it, and a sign-up its code
		// finishes is answered with log in's session.
		deps.Auth.signups = deps.SignupCode
		deps.SignupCode.auth = deps.Auth
	}
	deps.Auth.photoLink = deps.PhotoLink
	deps.Profile.photoLink = deps.PhotoLink
	if deps.Account != nil {
		deps.Account.photoLink = deps.PhotoLink
	}

	v1 := engine.Group("/v1")
	v1.Use(middleware.BodyLimit(middleware.MaxBodyBytes))
	deps.Auth.Register(v1)

	public := v1.Group("")
	deps.Username.Register(public)
	if deps.SignupCode != nil {
		deps.SignupCode.Register(public)
	}
	if deps.PasswordReset != nil {
		deps.PasswordReset.Register(public)
	}

	authed := v1.Group("")
	authed.Use(middleware.RequireAuth(deps.JWTSecret), middleware.RequireUser(deps.Users))
	deps.Profile.Register(authed)
	if deps.Account != nil {
		deps.Account.Register(authed)
	}
	if deps.DeleteAccount != nil {
		deps.DeleteAccount.Register(authed)
	}
	if deps.Spin != nil {
		if deps.Entry != nil && deps.Entry.photos != nil {
			deps.Spin.PhotoURL = deps.Entry.photos.Link
		}
		deps.Spin.Register(authed)
	}
	if deps.Wheel != nil {
		deps.Wheel.Register(authed)
	}
	if deps.Entry != nil {
		deps.Entry.Register(authed)
	}
	if deps.Diary != nil {
		deps.Diary.Register(authed)
	}
	if deps.Follow != nil {
		deps.Follow.photoLink = deps.PhotoLink
		deps.Follow.Register(authed)
	}
	if deps.Board != nil {
		if deps.Entry != nil {
			deps.Board.removeFiles = deps.Entry.removeFiles
		}
		deps.Board.photoLink = deps.PhotoLink
		deps.Board.Register(authed)
	}
	// The person page reads follows, the post rule and the Profile numbers,
	// so it is mounted when all three are.
	if deps.Follow != nil && deps.Board != nil && deps.Diary != nil {
		person := NewPersonHandler(deps.Follow.svc, deps.Board.svc, deps.Diary.svc)
		person.photoLink = deps.PhotoLink
		person.Register(authed)
	}
	if deps.Notifications != nil {
		deps.Notifications.photoLink = deps.PhotoLink
		deps.Notifications.Register(authed)
	}
	if deps.PushTokens != nil {
		deps.PushTokens.Register(authed)
	}
	if deps.SecondLooks != nil {
		deps.SecondLooks.Register(authed)
	}
	if deps.TestTools != nil {
		if deps.TestTools.users == nil {
			deps.TestTools.users = deps.Users
		}
		deps.TestTools.Register(authed)
	}

	return &Server{engine: engine}
}

// Engine returns the assembled gin.Engine, ready to be wrapped in an
// http.Server with explicit timeouts (cmd/api/main.go).
func (s *Server) Engine() *gin.Engine {
	return s.engine
}
