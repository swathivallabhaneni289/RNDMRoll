// Command api is the backend process entrypoint. It loads configuration,
// opens the database pool, constructs every repository and handler, wires
// them into httpapi.NewServer, and serves with graceful shutdown.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/swathivallabhaneni289/RNDMRoll/internal/adminalert"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/auth"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/board"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/clock"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/config"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/diary"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/httpapi"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/mail"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/notifications"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/purge"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/push"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/secondlook"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/social"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/spin"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/storage"
	"github.com/swathivallabhaneni289/RNDMRoll/internal/store/postgres"
)

const (
	// A Gin engine served without explicit timeouts holds a connection open
	// indefinitely on a slow client -- a standing denial-of-service exposure
	// rather than a tuning preference (T-01-SRV-04).
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 30 * time.Second
	// shutdownTimeout bounds how long an in-flight request (for example a
	// mid-write signup), and then the background work requests started
	// (phone pushes, Forgot password and sign-up code emails), get to finish
	// before the process exits on SIGINT or SIGTERM (T-01-SRV-06).
	shutdownTimeout = 15 * time.Second
)

func main() {
	// MustLoad panics on missing/invalid configuration, and NewPool below
	// pings once at construction, so a bad DATABASE_URL or missing required
	// variable stops the process at launch rather than at the first request
	// (T-01-SRV-05).
	cfg := config.MustLoad()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	ctx := context.Background()
	pool, err := postgres.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to open database pool", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	users := postgres.NewUserRepo(pool)
	refreshTokens := postgres.NewRefreshTokenRepo(pool)

	refreshSvc := auth.NewRefreshService(refreshTokens, cfg.RefreshTokenTTL)

	// The avatar store and the entry photo store share one set of storage
	// settings: one private bucket, which the server alone signs links to.
	storageConfig := storage.Config{
		S3Endpoint:        cfg.S3Endpoint,
		S3Region:          cfg.S3Region,
		S3Bucket:          cfg.S3Bucket,
		S3AccessKeyID:     cfg.S3AccessKeyID,
		S3SecretAccessKey: cfg.S3SecretAccessKey,
	}
	avatarStore, err := storage.NewAvatarStore(storageConfig)
	if err != nil {
		logger.Error("failed to construct avatar store", "error", err)
		os.Exit(1)
	}
	entryPhotos, err := storage.NewEntryPhotoStore(storageConfig)
	if err != nil {
		logger.Error("failed to construct entry photo store", "error", err)
		os.Exit(1)
	}
	// The purge's view of the same bucket: it lists and deletes the folders
	// of an account being deleted for good, and nothing else.
	accountFiles, err := storage.NewAccountFiles(storageConfig)
	if err != nil {
		logger.Error("failed to construct account file store", "error", err)
		os.Exit(1)
	}

	authHandler := httpapi.NewAuthHandler(users, refreshSvc, cfg.JWTSecret, cfg.AccessTokenTTL)
	profileHandler := httpapi.NewProfileHandler(users, avatarStore)
	usernameHandler := httpapi.NewUsernameHandler(users)
	// Every email goes out through mailSender: sign-up's and Forgot
	// password's codes, the password-changed emails and the report alerts. It
	// prints them to the log in test mode (MAIL_DRIVER=log) and sends them
	// with Resend otherwise.
	var mailSender mail.Sender
	if cfg.MailDriver == "log" {
		mailSender = mail.NewLogSender(os.Stdout)
	} else {
		mailSender = mail.NewResendSender(cfg.ResendAPIKey, cfg.MailFromAddress, cfg.MailFromName)
	}
	// The Postgres user repository is also the PasswordChanger: the password
	// and the sessions change in one transaction. A change emails the owner.
	accountHandler := httpapi.NewAccountHandler(users, users, refreshSvc, mailSender, cfg.JWTSecret, cfg.AccessTokenTTL)

	// The spin slice has its own clock. Normally it is real time; in test
	// mode (config.Load has already checked APP_ENV, the allow-list and the
	// database name) it is a per-account clock the test routes can move. It
	// goes to the spin service only: tokens, the rate limiter and refresh
	// expiry always use real time.
	var spinClock clock.Clock = clock.Real{}
	var testClock *clock.PerUser
	if cfg.SpinTestTools {
		testClock = clock.NewPerUser()
		spinClock = testClock
	}
	spinRepo := postgres.NewSpinRepo(pool)
	spinService := spin.NewService(spinRepo, spinClock, spin.NewSystemRand())

	// The entry handler is built over the same spin service, so a post, a skip
	// and Today all run under the same person lock and clock. NewServer gives
	// the spin handler the photo store's links.
	entryHandler := httpapi.NewEntryHandler(spinService, entryPhotos)

	// Follows, the Board and the bell run on the same clock as the spin
	// service. Photo links on the Board are signed only for visible posts.
	socialService := social.NewService(postgres.NewSocialRepo(pool), spinClock)
	boardService := board.NewService(postgres.NewBoardRepo(pool), socialService, spinService, spinClock, entryPhotos.Link)
	notificationsService := notifications.NewService(postgres.NewNotificationsRepo(pool), socialService, spinService)

	// The owner of a post or comment an admin removed asks for a second look
	// in the app (developer, 2026-11-19); the request keeps the owner's own
	// clock, as the decision log does.
	secondLookService := secondlook.NewService(postgres.NewSecondLookRepo(pool), spinService)

	// The diary and the Profile summary only read, through the pool, on the
	// same clock as the spin service. Followers are counted by follows.
	diaryService := diary.NewService(postgres.NewDiaryReader(pool), spinClock, socialService)

	deps := httpapi.Deps{
		Auth:     authHandler,
		Profile:  profileHandler,
		Username: usernameHandler,
		Account:  accountHandler,
		Spin:     httpapi.NewSpinHandler(spinService),
		Wheel:    httpapi.NewWheelHandler(spinService),
		Entry:    entryHandler,
		Diary:    httpapi.NewDiaryHandler(diaryService, entryPhotos),

		Follow:        httpapi.NewFollowHandler(socialService),
		Board:         httpapi.NewBoardHandler(boardService),
		Notifications: httpapi.NewNotificationsHandler(notificationsService, entryPhotos),
		SecondLooks:   httpapi.NewSecondLookHandler(secondLookService),

		// The Postgres user repository also asks for and cancels a deletion:
		// delete account marks the account, and log in inside the grace
		// period cancels it.
		DeleteAccount: httpapi.NewDeleteAccountHandler(users, users),

		// Every profile photo is signed with the photo store's links, the
		// way post photos are.
		PhotoLink: entryPhotos.Link,

		Users:     users,
		JWTSecret: cfg.JWTSecret,
		Logger:    logger,
	}
	// The admin web page (/admin) is mounted only when ADMIN_EMAILS names
	// at least one account. The cookie is Secure everywhere but test mode,
	// which runs over plain http on localhost.
	deps.DeepLinkScheme = cfg.DeepLinkScheme
	// The reset store spends a code and changes the password in one
	// transaction, so a change that fails never loses the code.
	deps.PasswordReset = httpapi.NewPasswordResetHandler(users, postgres.NewPasswordResetRepo(pool), mailSender, cfg.JWTSecret)
	// Sign-up emails a 6-digit code, and the account is made only once the
	// code is typed into the app (developer, 2026-11-24). The store keeps
	// each sign-up waiting for its code and makes the account in the
	// transaction that spends it; the codes are bound to their sign-ups with
	// the server's secret, as the reset's are.
	deps.SignupCode = httpapi.NewSignupCodeHandler(users, postgres.NewPendingSignupRepo(pool), mailSender, cfg.JWTSecret)
	var reportAlerts *adminalert.Alerts
	// The admins are the accounts these addresses have now, found once.
	// An address with no account is no admin until it has one and the
	// server starts again, and sign-up answers it as taken meanwhile, so
	// make the account first and add its address after.
	admins, missing, err := httpapi.FindAdminAccounts(ctx, users, cfg.AdminEmails)
	if err != nil {
		logger.Error("failed to look up the ADMIN_EMAILS accounts", "error", err)
		os.Exit(1)
	}
	// The app hides the admins' own accounts from everyone else (developer,
	// 2026-11-24): the table its reads check becomes exactly these. A start
	// that finds none (ADMIN_EMAILS left out, or naming no account) leaves
	// it as it was, so a forgotten setting never shows the admin to everyone.
	adminRepo := postgres.NewAdminRepo(pool)
	if len(admins) > 0 {
		if err := adminRepo.SetAdminAccounts(ctx, admins); err != nil {
			logger.Error("failed to store the admin accounts", "error", err)
			os.Exit(1)
		}
		logger.Info("admin accounts hidden in the app", "accounts", len(admins))
	} else {
		logger.Info("no admin accounts found: the ones hidden before stay hidden")
	}
	if len(cfg.AdminEmails) > 0 {
		for _, email := range missing {
			logger.Warn("ADMIN_EMAILS names an address no account has: it is not an admin, and sign-up refuses it. "+
				"Take it out of ADMIN_EMAILS, sign up with it, put it back and restart.", "email", email)
		}
		deps.Admin = httpapi.NewAdminHandler(adminRepo, users, entryHandler,
			cfg.JWTSecret, admins, cfg.AppEnv != "test")
		if len(admins) > 0 {
			// New reports are emailed to the admins (internal/adminalert), with
			// the reset code's sender: the log in test mode, Resend otherwise.
			reportAlerts = adminalert.New(mailSender, adminAddresses(cfg.AdminEmails, missing),
				strings.TrimRight(cfg.AppBaseURL, "/")+"/admin/go", logger)
			boardService.SetReportNotifier(reportAlerts)
			socialService.SetReportNotifier(reportAlerts)
			// And so is each new request for a second look, at once.
			secondLookService.SetNotifier(reportAlerts)
		}
	}
	authHandler.SetAdminEmails(cfg.AdminEmails)
	if cfg.SpinTestTools {
		deps.TestTools = httpapi.NewSpinTestTools(true, spinService, testClock, cfg.SpinTestUserEmails)
		logger.Warn("spin test tools are ON: the test clock and pretend-day routes answer for the listed accounts only",
			"app_env", cfg.AppEnv, "accounts", len(cfg.SpinTestUserEmails))
	}
	// Phone pushes (internal/push): the token routes are always on; sending
	// is a no-op until PUSH_DRIVER=expo (docs/PUSH-SETUP.md).
	pushRepo := postgres.NewPushRepo(pool)
	var pushNotifier *push.Notifier
	if cfg.PushDriver == "expo" {
		pushNotifier = push.NewNotifier(pushRepo, socialService, push.NewExpoSender(pushRepo, cfg.ExpoAccessToken, logger), logger)
		// A reply's push follows its target's day in play, by the spin clock.
		pushNotifier.SetClock(spinService)
		boardService.SetCommentNotifier(pushNotifier)
		socialService.SetFollowNotifier(pushNotifier)
	}
	deps.PushTokens = httpapi.NewPushTokenHandler(pushRepo)
	logger.Info("push notifications", "driver", cfg.PushDriver)

	server := httpapi.NewServer(deps)

	// Accounts whose owners asked for them to be deleted are deleted for good
	// once user.DeletionGracePeriod has passed (internal/purge): a first run
	// soon after start, then one an hour, each a bounded batch, one account
	// at a time, until shutdown.
	purgeCtx, stopPurge := context.WithCancel(context.Background())
	defer stopPurge()
	purger := purge.New(postgres.NewPurgeRepo(pool), accountFiles, logger)
	// Each run then deletes, with their photos, the posts and comments an
	// admin removed once admin.RemovalGrace has passed: in the same loop,
	// after the accounts, so the two never hold rows of one account at once.
	purger.SetRemoved(postgres.NewRemovedPurgeRepo(pool))
	// Then the photos owners added to a second look, 30 days after the
	// removal whatever the answer (developer, 2026-11-19).
	purger.SetSecondLooks(postgres.NewSecondLookPurgeRepo(pool))
	// And last, the sign-ups never finished: each holds a password hash, a
	// name and a birthday, so it goes once its code has expired and it is an
	// hour old (the hourly cap per email counts it until then).
	purger.SetSignups(postgres.NewPendingSignupRepo(pool))
	purger.Start(purgeCtx)

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.Engine(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
	}

	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("server starting", "port", cfg.Port)
		serverErrors <- httpServer.ListenAndServe()
	}()

	shutdownSignal := make(chan os.Signal, 1)
	signal.Notify(shutdownSignal, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-serverErrors:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server error", "error", err)
			os.Exit(1)
		}
	case sig := <-shutdownSignal:
		logger.Info("shutdown signal received", "signal", sig.String())
		// The purge starts no new account from here. One in progress stops
		// at its next storage call and rolls back; its row stays for the
		// next start, and the files already deleted stay deleted.
		stopPurge()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		// An in-flight signup that is mid-write finishes rather than being
		// severed: Shutdown stops accepting new connections and waits for
		// active ones to complete, up to shutdownTimeout.
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed, forcing close", "error", err)
			_ = httpServer.Close()
		} else {
			// Then the work the requests left running gets the rest of that
			// time. Only after a clean Shutdown: no handler can start more
			// while this waits.
			waits := []func(){deps.PasswordReset.Wait, deps.SignupCode.Wait, accountHandler.Wait, purger.Wait}
			if pushNotifier != nil {
				waits = append(waits, pushNotifier.Wait)
			}
			if !waitAll(shutdownCtx, waits...) {
				logger.Warn("background work cut off at shutdown")
			}
		}
		// Reports still waiting for their email go out now: they are kept
		// only in memory.
		reportAlerts.Close(shutdownCtx)
	}

	logger.Info("server stopped")
}

// adminAddresses are the ADMIN_EMAILS addresses that have an account (all
// but missing), each once, in lower case.
func adminAddresses(all, missing []string) []string {
	skip := map[string]bool{}
	for _, m := range missing {
		skip[strings.ToLower(strings.TrimSpace(m))] = true
	}
	var out []string
	for _, a := range all {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" && !skip[a] {
			skip[a] = true
			out = append(out, a)
		}
	}
	return out
}

// waitAll runs each wait in turn and reports whether all of them returned
// before ctx ended.
func waitAll(ctx context.Context, waits ...func()) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, wait := range waits {
			wait()
		}
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}
