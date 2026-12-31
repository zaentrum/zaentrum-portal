// Command server is the portal-api: the launchpad registry (apps / spaces /
// tiles) behind the zaentrum portal. It serves the assembled launchpad to any
// signed-in user and CRUD to realm admins (the settings console). Folded into
// the zaentrum-portal repo — the shell configuring itself — it builds as its
// own image and runs as its own Deployment.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/api"
	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/dbbrowse"
	"github.com/zaentrum/zaentrum-portal/server/internal/eventtap"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
	"github.com/zaentrum/zaentrum-portal/server/internal/mail"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
	"github.com/zaentrum/zaentrum-portal/server/internal/script"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

func main() {
	// A script's process is this program too. It has nothing of what follows.
	if script.Started(os.Args) {
		script.Main()
	}
	if err := run(); err != nil {
		log.Fatalf("fatal: %v", err)
	}
}

func run() error {
	cfg := config.Load()

	// Server-lifetime context; cancelled on shutdown so the OIDC retry
	// goroutine stops with the server.
	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()

	st, err := store.New(bgCtx, cfg.DatabaseURL, cfg.DatabaseUser, cfg.DatabasePassword)
	if err != nil {
		return err
	}
	// Curated read-only DB browser for the admin debug console. Opens a small
	// read-only pool per database lazily, all derived from the portal DSN.
	br := dbbrowse.New(cfg.DatabaseURL, cfg.DatabaseUser, cfg.DatabasePassword)
	// A pool's close waits for its connections, and one to a database that
	// doesn't answer comes back late or never: the process ends all the same.
	defer closeWithin(3*time.Second, br.Close, st.Close)

	// Apply the embedded, idempotent schema + seed on boot (no init job).
	if err := st.Migrate(bgCtx, db.Migrations, cfg.AdminRole); err != nil {
		return err
	}
	// What addons add to the apps, decided again for the manifest kept where
	// a writer that knows no contributions changed it (an older image).
	if err := st.ReconcileContributions(bgCtx); err != nil {
		return err
	}
	// Subdomain-routed deployments: point the chino tile at its real origin
	// (only while the registry still carries the seed default — admin edits win).
	if err := st.ApplyChinoPublicURL(bgCtx, cfg.ChinoPublicURL); err != nil {
		return err
	}

	jwt, err := auth.NewJWTVerifier(bgCtx, cfg.OIDCIssuer, cfg.Audience, cfg.AdminRole, cfg.AudienceRequired, cfg.AuthDisabled)
	if err != nil {
		return err
	}
	authMW := auth.NewMiddleware(jwt, auth.Policy{AdminRole: cfg.AdminRole, AddonRole: cfg.AddonRole, AdminClients: cfg.AdminClients})
	if !jwt.Disabled() {
		if len(cfg.AdminClients) == 0 {
			log.Printf("auth: PORTAL_ADMIN_CLIENTS names no client — no token is accepted for admin requests")
		} else {
			log.Printf("auth: admin requests take tokens issued to %v", cfg.AdminClients)
		}
	}

	// Operator / instances console. The k8s client is in-cluster; when not
	// running in a cluster it reports Available()==false and the operator API
	// degrades gracefully (the console shows an "unavailable" note).
	kc, err := k8s.New()
	if err != nil {
		return err
	}
	if kc.InCluster() {
		log.Printf("operator: managing instances in namespace %q", kc.Namespace())
		// Guard-rail: auth-disabled + in-cluster would grant unauthenticated
		// callers admin over real Deployment/CR mutations via the SA. Never do
		// this in a cluster — shout loudly if someone configured it that way.
		if cfg.AuthDisabled || cfg.OIDCIssuer == "" {
			log.Printf("SECURITY WARNING: AUTH is DISABLED while running in a cluster — the operator console is UNAUTHENTICATED with cluster-write rights. Set OIDC_ISSUER and unset AUTH_DISABLED.")
		}
	} else {
		log.Printf("operator: not running in a cluster — instances console disabled")
	}
	opSvc := operator.New(kc, cfg)

	// Kafka event tap for the admin debug console. Best-effort: disabled when
	// KAFKA_BROKERS is unset, and started in the background so a slow/absent bus
	// never blocks boot. Runs for the server lifetime (stops with bgCtx).
	var tap *eventtap.Tap
	if brokers := eventtap.SplitBrokers(cfg.KafkaBrokers); len(brokers) > 0 {
		tlsCfg, err := eventtap.MaybeTLS(cfg.KafkaCertDir)
		if err != nil {
			log.Printf("kafka tap: TLS material in %q unreadable (%v); tap disabled", cfg.KafkaCertDir, err)
		} else {
			tap = eventtap.New(eventtap.Config{Brokers: brokers, TLS: tlsCfg, TopicPrefix: cfg.KafkaTopicPrefix})
			go tap.Start(bgCtx)
		}
	} else {
		log.Printf("kafka tap: KAFKA_BROKERS unset — event console will report unavailable")
	}

	// Whether scripts run here is known before a flow needs one.
	scripts := script.New()
	if cfg.AutomationsEnabled {
		go func() { log.Print(scripts.Look(bgCtx)) }()
	}

	r := chi.NewRouter()
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)

	// Health (public — also whitelisted in the auth middleware).
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { writeText(w, "ok\n") })
	r.Get("/actuator/health/liveness", func(w http.ResponseWriter, _ *http.Request) { writeText(w, `{"status":"UP"}`) })
	r.Get("/actuator/health/readiness", func(w http.ResponseWriter, req *http.Request) {
		if err := st.Ping(req.Context()); err != nil {
			http.Error(w, `{"status":"DOWN"}`, http.StatusServiceUnavailable)
			return
		}
		writeText(w, `{"status":"UP"}`)
	})

	// Registry surface. Register applies Authn per-route: the embedded-app proxy
	// is open (a browser cannot attach a bearer to a module import / <link>),
	// everything else requires a signed-in user.
	registry := api.New(st, cfg, opSvc, tap, br)
	registry.UseScripts(scripts)
	// A database that was restored since it was written last: every run that
	// goes on is stopped and every automation paused, before anything may
	// begin and before a request is answered.
	if err := registry.MeetRestore(bgCtx); err != nil {
		return err
	}
	registry.Register(r, authMW)
	// The key an addon's passes are signed with, read now and again every half
	// minute, so a key replaced in its Secret is taken up. Stops with bgCtx.
	registry.StartPass(bgCtx)
	switch {
	case cfg.PeopleClientID == "":
		log.Printf("people: no people client — people live in the identity provider, and the People page says so")
	case cfg.PeopleClientSecret == "":
		log.Printf("people: the people client %s has no secret (PORTAL_PEOPLE_CLIENT_SECRET) — the People page is not set up", cfg.PeopleClientID)
	default:
		log.Printf("people: managing realm %s as %s at %s; invites hold %s", cfg.PeopleRealm, cfg.PeopleClientID, cfg.PeopleKeycloakURL, cfg.InviteTTL)
	}
	if cfg.AccountDeletionToken == "" {
		log.Printf("people: no account deletion token (PORTAL_ACCOUNT_DELETION_TOKEN) — accounts are not deleted from the apps")
	}
	// Mail: where it goes, never the sender's address.
	switch m := cfg.Mail.Effective(); {
	case !m.SetUp():
		log.Printf("mail: not set up (PORTAL_MAIL_HOST, PORTAL_MAIL_FROM) — no mail is sent")
	case !mail.KnownEncryption(m.Encryption):
		log.Printf("mail: PORTAL_MAIL_ENCRYPTION %q is none of starttls, tls and none — no mail is sent", m.Encryption)
	default:
		signIn := "signing in"
		if m.Username == "" {
			signIn = "with no sign-in"
		}
		log.Printf("mail: sending through %s, port %d, %s, %s", m.Host, m.Port, m.Encryption, signIn)
	}
	// Chart addons the operator reports ready are registered from their primary
	// Service; outside a cluster this returns at once. Stops with bgCtx.
	go registry.RunAddonRegistration(bgCtx)
	// What ships with the platform and the addons is loaded into the
	// automations at start and as the descriptors are read. Stops with bgCtx.
	go registry.RunAutomations(bgCtx)
	// The expired keys of portal-api's own commands go now and every hour.
	// Stops with bgCtx.
	go registry.RunCommandKeySweep(bgCtx)
	// Notices past their retention go now and every hour. Stops with bgCtx.
	log.Printf("notices: kept %s, a person's newest %d", cfg.NoticeRetention, store.NoticesKept)
	go registry.RunNoticeSweep(bgCtx)
	// The log of the automations' runs: cut and deleted once an hour, whether
	// the runner is on or off. Stops with bgCtx.
	go registry.RunKeeping(bgCtx)
	// The platform's alerts: its status read every 60 seconds, their mails
	// on a loop of their own. Stops with bgCtx.
	alertsDone := make(chan struct{})
	go func() {
		defer close(alertsDone)
		registry.RunAlerts(bgCtx)
	}()

	// The runner of the automations, or, switched off, the end of every run that
	// goes on. It is stopped before the rest, so that a call under way has the
	// time there is.
	runnerCtx, stopRunner := context.WithCancel(context.Background())
	defer stopRunner()
	runnerDone := make(chan struct{})
	go func() {
		defer close(runnerDone)
		registry.RunRuns(runnerCtx)
	}()

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		// Bound response writes so a slow/large handler (e.g. the support bundle,
		// which self-caps at 60s) can't hold a connection open indefinitely. All
		// endpoints are request/response (no streaming), so this is safe.
		WriteTimeout: 120 * time.Second,
	}

	go func() {
		log.Printf("portal-api listening on :%s (registry /api/portal)", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Println("shutting down…")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	stopRunner()
	err = srv.Shutdown(shutdownCtx)
	// The alerts stop: a check or a mail in flight ends with the context, a
	// try it left is made again by the next portal-api.
	bgCancel()
	select {
	case <-alertsDone:
	case <-shutdownCtx.Done():
	}
	select {
	case <-runnerDone:
	case <-shutdownCtx.Done():
	}
	return err
}

// closeWithin closes what there is, all at once, and waits for it no longer
// than most.
func closeWithin(most time.Duration, closes ...func()) {
	var open sync.WaitGroup
	for _, fn := range closes {
		open.Add(1)
		go func() {
			defer open.Done()
			fn()
		}()
	}
	done := make(chan struct{})
	go func() {
		open.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(most):
		log.Printf("the database's connections did not close in %s, and the process ends without", most)
	}
}

func writeText(w http.ResponseWriter, s string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(s))
}
