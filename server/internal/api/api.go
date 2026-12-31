// Package api exposes the portal registry over REST. The launchpad + identity
// reads are available to any signed-in user; apps/spaces/tiles writes are gated
// on the realm admin role by the router (see auth.Middleware.RequireAdmin).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/catalog"
	"github.com/zaentrum/zaentrum-portal/server/internal/chino"
	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/dbbrowse"
	"github.com/zaentrum/zaentrum-portal/server/internal/eventtap"
	"github.com/zaentrum/zaentrum-portal/server/internal/factbus"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
	"github.com/zaentrum/zaentrum-portal/server/internal/katalog"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
	"github.com/zaentrum/zaentrum-portal/server/internal/people"
	"github.com/zaentrum/zaentrum-portal/server/internal/ratelimit"
	"github.com/zaentrum/zaentrum-portal/server/internal/redact"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

type API struct {
	reg    registryStore
	addons addonStore
	cfg    config.Config
	op     *operator.Service
	tap    *eventtap.Tap
	br     *dbbrowse.Browser
	// workloads is op as the addon endpoints read it; nil when op is.
	workloads workloadSource
	// charts is op as the chart addon endpoints use it; nil when op is.
	charts chartClient
	// registration is the chart addon registration loop's state.
	registration chartRegistration
	// setup is the first-run record; katalog the catalog manager the setup
	// checklist reads, nil when none is configured (setup.go).
	setup   setupStore
	katalog katalogAPI
	// library keeps the catalog's library answers (storagelibrary.go).
	library libraryReads
	// libraries is katalog-manager as the people routes ask it for the
	// catalog's libraries (rights.go); nil when none is configured.
	libraries librariesAPI

	// people is the realm's people (people.go), nil with an external
	// identity provider; invites their invites; inviteIP and inviteToken
	// the public invite endpoints' limits; chino the chino-api that deletes
	// a deleted person's data, and undoes that deletion where the account
	// stays, nil when none is configured; lock the chino-api that keeps
	// the accounts' codes, nil without its address (security.go).
	people      *people.Service
	invites     inviteStore
	inviteIP    *ratelimit.Limiter
	inviteToken *ratelimit.Limiter
	chino       *chino.Client
	lock        *chino.LockClient
	// codes are the deleted accounts whose code chino-api has still to
	// clear, codeRuns counts the tries that run beside requests, and
	// codesAfter is until when, in Unix nanoseconds, no run over the open
	// ids starts (peoplecodes.go).
	codes      codeStore
	codeRuns   sync.WaitGroup
	codesAfter atomic.Int64
	// notices are what addons tell people (notices.go); noticeAddon and
	// noticePerson the limits of posting them, per addon and per person
	// posting to themselves.
	notices      noticeStore
	noticeAddon  *ratelimit.Limiter
	noticePerson *ratelimit.Limiter
	// alerts are the platform's alerts (alerts.go), and alertWatch what
	// their loop keeps between checks.
	alerts     alertStore
	alertWatch alertWatch
	// pass is the key portal-api signs an addon's passes with, and the set
	// of keys it publishes (pass.go); issuerFallback says once that a pass's
	// issuer is the request's origin, without PORTAL_PUBLIC_URL.
	pass           *pass.Keeper
	issuerFallback sync.Once
	// tokenless is when a call without the account deletion token and without
	// a sign-in was last logged, in Unix nanoseconds (fromChino).
	tokenless atomic.Int64
	// calls are the bounds of the calls for the apps, and the reads kept
	// (appscall.go); catalog the katalog-api a section's title is read at,
	// nil when none is configured.
	calls   *appsCalls
	catalog *catalog.Client
	// now is the clock; time.Now unless a test sets one.
	now func() time.Time
	// runGate is how much of the database the automations' runner uses at once
	// (automationruns.go).
	runGate runner.Gate
	// runLong is the turn of what is long, of the runs and the tests together.
	runLong chan struct{}
	// loop is the runner while it runs, to wake it at a start or a stop.
	loop atomic.Pointer[runner.Loop]
	// trials are the tests of flows carried out here while the runner runs
	// (automationtest.go).
	trials atomic.Pointer[runner.Trials]
	// bus is the reading of the facts while the runner runs.
	bus atomic.Pointer[factbus.Bus]
	// autos are the automations' tables, nil where the API has no database;
	// loads is what their loading keeps (automationloader.go).
	autos *store.Store
	loads automationLoads
	// alertSound is what the alerts' checks of the run log came to
	// (automationstopped.go); the checks' loop alone uses it.
	alertSound soundness
	// self is portal-api's own handler, which its own automations' calls go
	// to (automationcall.go).
	self http.Handler
	// scripts runs the code of script steps, nil where none runs, and codesRead
	// is what the codes of definitions came to (automationscripts.go).
	scripts   scriptHost
	codesRead readCodes
	// flows are the approved versions as others may run them.
	flows flowsRead
}

// addonStore is the part of the registry the addon endpoints and capability
// discovery use. *store.Store implements it; tests substitute an in-memory one.
type addonStore interface {
	ListApps(ctx context.Context) ([]model.App, error)
	GetApp(ctx context.Context, key string) (*model.App, error)
	ListSpaces(ctx context.Context) ([]model.Space, error)
	ListAddons(ctx context.Context) ([]model.Addon, error)
	GetAddon(ctx context.Context, key string) (*model.Addon, error)
	WorkloadClaims(ctx context.Context) (map[string]string, error)
	InstallAddon(ctx context.Context, in store.AddonInstall) ([]model.AddonContribution, error)
	RemoveAddon(ctx context.Context, key, declaredSpace string) (store.AddonRemoval, error)
	SetContributionOn(ctx context.Context, addon, key string, on bool) ([]model.AddonContribution, error)
	ApproveWaiting(ctx context.Context, addon, manifestSHA, waitingSHA, key string) ([]model.AddonContribution, []string, error)
	SetRegistrationError(ctx context.Context, name, msg string) error
	RegistrationErrors(ctx context.Context) (map[string]string, error)
}

// registryStore is the registry as the launchpad, the registry console, the
// slot API and the app proxy use it. *store.Store implements it; tests
// substitute an in-memory one, so the rules those handlers keep are tested
// without a database.
type registryStore interface {
	Launchpad(ctx context.Context, roles []string) (model.Launchpad, error)
	ListApps(ctx context.Context) ([]model.App, error)
	GetApp(ctx context.Context, key string) (*model.App, error)
	UpsertApp(ctx context.Context, app model.App) error
	InsertApp(ctx context.Context, row model.App) error
	PatchApp(ctx context.Context, key string, change func(*model.App) error) error
	DeleteApp(ctx context.Context, key string) error
	ListSpaces(ctx context.Context) ([]model.Space, error)
	GetSpace(ctx context.Context, key string) (*model.Space, error)
	UpsertSpace(ctx context.Context, sp model.Space) error
	InsertSpace(ctx context.Context, row model.Space) error
	PatchSpace(ctx context.Context, key string, change func(*model.Space) error) error
	DeleteSpace(ctx context.Context, key string) error
	ListTiles(ctx context.Context) ([]model.Tile, error)
	GetTile(ctx context.Context, key string) (*model.Tile, error)
	UpsertTile(ctx context.Context, t model.Tile) error
	InsertTile(ctx context.Context, row model.Tile) error
	PatchTile(ctx context.Context, key string, change func(*model.Tile) error) error
	DeleteTile(ctx context.Context, key string) error
	ListExtensions(ctx context.Context) ([]model.Extension, error)
	ListExtensionsForSlot(ctx context.Context, slot string) ([]model.Extension, error)
	GetExtension(ctx context.Context, key string) (*model.Extension, error)
	UpsertExtension(ctx context.Context, e model.Extension) error
	InsertExtension(ctx context.Context, row model.Extension) error
	PatchExtension(ctx context.Context, key string, change func(*model.Extension) error) error
	DeleteExtension(ctx context.Context, key string) error
}

func New(st *store.Store, cfg config.Config, op *operator.Service, tap *eventtap.Tap, br *dbbrowse.Browser) *API {
	a := &API{reg: st, addons: st, setup: st, invites: st, codes: st, notices: st, alerts: st, autos: st, cfg: cfg, op: op, tap: tap, br: br}
	a.loads.init()
	a.loads.release = a.operatorRelease
	a.registration.kick = make(chan struct{}, 1)
	a.alertWatch.kick = make(chan struct{}, 1)
	a.inviteIP, a.inviteToken = newInviteLimits()
	a.noticeAddon, a.noticePerson = newNoticeLimits()
	a.pass = pass.NewKeeper(cfg.PassKeyFile, st)
	a.runGate = runner.NewGate()
	a.runLong = make(chan struct{}, 1)
	a.calls = newAppsCalls()
	a.catalog = catalog.New(cfg.KatalogAPIURL)
	if cfg.PeopleClientID != "" {
		kc := keycloak.New(keycloak.Config{
			URL: cfg.PeopleKeycloakURL, Realm: cfg.PeopleRealm, ClientID: cfg.PeopleClientID, ClientSecret: cfg.PeopleClientSecret,
		})
		a.people = people.New(kc, cfg.AdminRole, cfg.UserRole, cfg.PeopleHidden)
	}
	a.chino = chino.New(cfg.ChinoAPIURL, cfg.AccountDeletionToken)
	a.lock = chino.NewLock(cfg.ChinoAPIURL)
	if op != nil {
		a.workloads = op // never a typed nil inside the interface
		a.charts = op
	}
	if kc := katalog.New(cfg.KatalogManagerURL); kc != nil {
		a.katalog = kc // likewise
		a.libraries = kc
	}
	return a
}

// Register mounts the registry routes under /api/portal. Authn is applied here
// per-route: an embedded app's public bundle and CLI discovery are open, and
// everything else requires a signed-in user. Admin writes are additionally
// gated via mw.RequireAdmin.
func (a *API) Register(r chi.Router, mw *auth.Middleware) {
	a.self = r
	r.Route("/api/portal", func(r chi.Router) {
		// A request that carries an automation's pass is answered by the
		// pass's own rules, or refused: it reaches no route below
		// (automationgate.go).
		r.Use(a.automationGate)

		// Embedded apps: the shell hosts an app in its own page and everything
		// that app loads — its module bundle and its API — comes back through
		// here, so the portal stays the single front door. Its public bundle
		// is open — the browser fetches it with a plain import() and <link>,
		// which carry no bearer — and everything else it serves takes a
		// signed-in user (appproxy.go). The SSRF guard limits the destination
		// to a registered in-cluster app.
		r.Handle("/apps/{key}/*", a.proxyAuth(mw, http.HandlerFunc(a.appProxy)))

		// CLI capability discovery — also deliberately unauthenticated: the
		// zae CLI probes it before any login flow exists, and it aggregates
		// route METADATA of an open-source platform, not data. See
		// clidiscovery.go for the SSRF reasoning (candidates come only from
		// the platform's own registries, never from the request).
		r.Get("/cli/discovery", a.cliDiscovery)

		// Invites — open too: the person they are for has no password to
		// sign in with yet. The token is the credential: 32 random bytes,
		// stored as their SHA-256, used once, limited per client address
		// and per token (people.go).
		r.Get("/invites/{token}", a.getInvite)
		r.Post("/invites/{token}", a.acceptInvite)

		// The public half of the key portal-api signs an addon's passes with,
		// as a JWK Set — open too: an addon reads it to check a pass, and
		// signs in nowhere (pass.go).
		r.Get("/pass/keys", a.passKeys)

		// A picture of what an addon adds to the apps, at the sealed
		// address the content names — open too: an app's request for a
		// picture carries no sign-in, and the seal says whom it was made
		// for and when it ends (apps.go).
		r.Get("/contributions/chino/{addon}/pictures/{seal}", a.picture)

		// Whether an account is gone, for chino-api with the account deletion
		// token and nobody's sign-in (accountgone.go).
		r.Get("/accounts/{sub}", a.accountState)

		// Everything below needs a signed-in user.
		r.Group(func(r chi.Router) {
			r.Use(mw.Authn)

			// Reads for any signed-in user.
			r.Get("/launchpad", a.launchpad)
			r.Get("/me", a.me)
			// The signed-in person's own account, deleted: chino-api calls it
			// with the person's bearer and the account deletion token, and
			// deletes their data once it is gone (people.go).
			r.Delete("/me", a.deleteMe)
			// Product apps read the enabled extension contributions for a slot
			// (chino forwards the user's bearer here). Any signed-in user.
			r.Get("/slots/{slot}", a.slotExtensions)

			// What the addons add to the apps: the person's contributions,
			// one's content prepared from its declared read, and a declared
			// action (apps.go).
			r.Get("/contributions/chino", a.listContributionsForApps)
			r.Get("/contributions/chino/{addon}/{key}", a.contributionContent)
			r.Post("/contributions/chino/{addon}/{key}/actions/{action}", a.runAction)

			// Notices: what addons tell the signed-in person — their own and
			// nobody else's, read, marked read and deleted (chino-api
			// forwards the person's bearer here) — and one a person posts to
			// themselves, from an installed addon they name (notices.go).
			r.Get("/me/notices", a.myNotices)
			r.Post("/me/notices", a.postOwnNotice)
			r.Post("/me/notices/read-all", a.readAllNotices)
			r.Post("/me/notices/{id}/read", a.readNotice)
			r.Delete("/me/notices/{id}", a.deleteNotice)
			// An addon's service account tells one person something, as that
			// addon and no other.
			r.With(mw.RequireAddon).Post("/notices", a.postNotice)

			// Registry administration (settings console).
			r.Group(func(ar chi.Router) {
				ar.Use(noteRefusedChange)
				ar.Use(mw.RequireAdmin)

				// Addon installation: pull the addon's manifest and materialise
				// its app, tiles, slot rows and component group — see addons.go.
				ar.Get("/addons", a.listAddons)
				ar.Post("/addons", a.installAddon)
				ar.Get("/addons/{key}", a.getAddon)
				ar.Delete("/addons/{key}", a.removeAddon)

				// What addons add to the apps: each contribution's switch, and
				// an admin's approval of what waits — see switches.go.
				ar.Get("/contributions", a.listContributions)
				ar.Get("/addons/{addon}/contributions", a.getAddonContributions)
				ar.Get("/addons/{addon}/contributions/{key}", a.getContribution)
				ar.Patch("/addons/{addon}/contributions/{key}", a.switchContribution)
				ar.Post("/addons/{addon}/contributions/approve", a.approveContributions)

				// Addons as Helm charts: portal-api writes the ZaentrumAddon
				// and its values Secret; the operator plans and installs the
				// chart — see addoncharts.go.
				ar.Get("/addon-charts", a.addonChartsStatus)
				ar.Post("/addon-charts", a.createAddonChart)
				ar.Get("/addon-charts/{name}", a.getAddonChart)
				ar.Patch("/addon-charts/{name}", a.patchAddonChart)
				ar.Delete("/addon-charts/{name}", a.removeAddonChart)
				ar.Post("/addon-charts/{name}/install", a.installAddonChart)

				ar.Get("/apps", a.listApps)
				ar.Post("/apps", a.addApp)
				ar.Patch("/apps/{key}", a.patchApp)
				ar.Delete("/apps/{key}", a.deleteApp)

				ar.Get("/spaces", a.listSpaces)
				ar.Post("/spaces", a.addSpace)
				ar.Patch("/spaces/{key}", a.patchSpace)
				ar.Delete("/spaces/{key}", a.deleteSpace)

				ar.Get("/tiles", a.listTiles)
				ar.Post("/tiles", a.addTile)
				ar.Patch("/tiles/{key}", a.patchTile)
				ar.Delete("/tiles/{key}", a.deleteTile)

				// Operator / instances console (view running services, scale, update,
				// monitor). Admin-only — it manages the platform's Deployments / CR.
				ar.Get("/operator", a.operatorGet)
				ar.Patch("/operator", a.operatorPatch)
				ar.Post("/operator/apply-update", a.operatorApplyUpdate)
				// Ask the operator to verify the platform now (verification.go
				// in the operator package): one annotation, the operator runs it.
				ar.Post("/operator/verify", a.operatorVerify)
				ar.Post("/operator/instances/{name}/scale", a.instanceScale)
				ar.Post("/operator/instances/{name}/restart", a.instanceRestart)

				// Debug: container logs (secrets redacted). Admin-only, read-only.
				ar.Get("/debug/pods", a.debugPods)
				ar.Get("/debug/logs", a.debugLogs)

				// Debug: Kafka event tap — live topology + recent events (redacted).
				ar.Get("/debug/kafka/topology", a.kafkaTopology)
				ar.Get("/debug/kafka/events", a.kafkaEvents)

				// Debug: curated read-only DB browser (whitelisted tables, masked).
				ar.Get("/debug/db/tables", a.dbTables)
				ar.Get("/debug/db/rows", a.dbRows)

				// Debug: downloadable support bundle (all sections secret-scrubbed).
				ar.Get("/debug/support-bundle", a.supportBundle)

				// First-run setup: the checklist the launchpad shows an admin
				// until one marks it done, each step read live (setup.go).
				ar.Get("/setup", a.getSetup)
				ar.Get("/setup/complete", a.setupCompletion)
				ar.Post("/setup/complete", a.completeSetup)
				ar.Delete("/setup/complete", a.reopenSetup)
				ar.Post("/setup/metadata", a.setTMDBKey)
				ar.Post("/setup/library/scan", a.startScan)

				// People: one account per person, an admin's to add, change,
				// invite and delete, through the realm's people client
				// (people.go). Each also tries, beside the request, the codes
				// of deleted accounts still to be cleared (peoplecodes.go).
				ar.Group(func(pr chi.Router) {
					pr.Use(a.openCodesGo)
					pr.Get("/people", a.listPeople)
					pr.Post("/people", a.createPerson)
					pr.Patch("/people/{id}", a.patchPerson)
					pr.Delete("/people/{id}", a.deletePerson)
					pr.Post("/people/{id}/invite", a.invitePerson)
					// One person, with what guards their account: their code,
					// which chino-api keeps, and their second factor
					// (security.go).
					pr.Get("/people/{id}", a.getPerson)
					pr.Delete("/people/{id}/lock", a.clearCode)
					pr.Delete("/people/{id}/second-factor", a.removeSecondFactor)
				})

				// Each addon's notices, counted — never what they say
				// (notices.go).
				ar.Get("/notices", a.noticeCounts)

				// Mail: the SMTP server the platform sends through, kept in
				// the platform's resource, and the test mail (mail.go).
				ar.Get("/mail", a.getMail)
				ar.Put("/mail", a.putMail)
				ar.Patch("/mail", a.patchMail)
				ar.Delete("/mail", a.deleteMail)
				ar.Post("/mail/test", a.testMail)

				// Alerts: the platform's five, raised from its status every
				// 60 seconds, their thresholds, and which the admin has seen
				// (alerts.go).
				ar.Get("/alerts", a.getAlerts)
				ar.Patch("/alerts/settings", a.patchAlertSettings)
				ar.Post("/alerts/read-all", a.readAllAlerts)
				ar.Post("/alerts/{id}/read", a.readAlert)

				// Backups: what the operator says of the databases' backups,
				// their settings, a backup now, and a restore (backups.go).
				ar.Get("/backups", a.getBackups)
				ar.Patch("/backups", a.patchBackups)
				ar.Post("/backups", a.backUpNow)
				ar.Post("/backups/look", a.lookAtBackups)
				ar.Post("/backups/{name}/restore", a.restoreBackup)

				// Storage: the volumes the operator measured, what the
				// library takes, and a measuring now (storage.go).
				ar.Get("/storage", a.getStorage)
				ar.Post("/storage/measure", a.measureStorage)

				// Automations: kept in the portal's database, each with its
				// draft and its versions (automations.go).
				a.automationRoutes(ar)
			})

			// UI extension registry — writable by a human admin OR an addon's
			// service account (so an addon self-registers its own seam on install).
			r.Group(func(er chi.Router) {
				er.Use(mw.RequireAdminOrAddon)
				er.Get("/extensions", a.listExtensions)
				er.Post("/extensions", a.addExtension)
				er.Patch("/extensions/{key}", a.patchExtension)
				er.Delete("/extensions/{key}", a.deleteExtension)
			})
		})
	})
}

// ─── operator / instances ────────────────────────────────────────────────────

// operatorGet returns the whole console state in one call: whether instance
// management is available (in-cluster), the operator (Zaentrum CR) summary, and the
// live instances.
func (a *API) operatorGet(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"available": false, "operator": map[string]any{"present": false}, "instances": []any{}}
	if a.op == nil || !a.op.Available() {
		out["operator"] = map[string]any{"present": false, "note": "instance management is unavailable (not running in a cluster)"}
		writeJSON(w, http.StatusOK, out)
		return
	}
	info, _ := a.op.OperatorInfo(r.Context())
	instances, err := a.op.Instances(r.Context())
	if err != nil {
		out["available"] = true
		out["operator"] = info
		out["error"] = err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "operator": info, "instances": instances})
}

// The four writes below answer with what the write produced — a generation —
// rather than 204. A client that changes the platform and then waits has
// nothing else to wait on: the replica counters describe whatever pods exist,
// including the ones from before the write, so a wait keyed on them reports
// success while the rollout has not started. 204 is kept nowhere; the SPA
// ignores the body either way, and an older client that expects no body reads
// one it does not look at.

func (a *API) operatorPatch(w http.ResponseWriter, r *http.Request) {
	if !a.operatorReady(w) {
		return
	}
	// pipeline switches the media pipeline (spec.features.pipeline). An older
	// portal-api refuses the field as unknown, which is how a console tells.
	var body struct {
		Version    *string `json:"version"`
		Channel    *string `json:"channel"`
		UpdateMode *string `json:"updateMode"`
		Pipeline   *bool   `json:"pipeline"`
	}
	if !decode(w, r, &body) {
		return
	}
	out, err := a.op.SetOperator(r.Context(), operator.OperatorChange{
		Version: body.Version, Channel: body.Channel, UpdateMode: body.UpdateMode, Pipeline: body.Pipeline,
	})
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	if body.Pipeline != nil {
		// Who switched it, in the log: the request reaches the cluster as
		// portal-api's own service account.
		log.Printf("operator: %s switched the media pipeline %s", requester(r), onOff(*body.Pipeline))
	}
	writeJSON(w, http.StatusOK, out)
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (a *API) operatorApplyUpdate(w http.ResponseWriter, r *http.Request) {
	if !a.operatorReady(w) {
		return
	}
	// version names the update the caller decided on — the one it was shown —
	// so that applying one the operator has since replaced is refused (409)
	// instead of rolling the platform to a version nobody chose. Without it
	// there is nothing to hold the operator's answer against, so it is
	// required.
	var body struct {
		Version string `json:"version"`
	}
	if !decodeOptional(w, r, &body) {
		return
	}
	version := strings.TrimSpace(body.Version)
	if version == "" {
		badRequest(w, `apply-update names the update it applies: {"version": "<operator.availableUpdate>"}, as GET /api/portal/operator shows it — so that one the operator has replaced since is refused, not applied`)
		return
	}
	out, err := a.op.ApplyUpdate(r.Context(), version)
	switch {
	case errors.Is(err, operator.ErrUpdateChanged):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		badRequest(w, err.Error())
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

// operatorVerify asks the operator to verify the platform now, and answers 202
// with the request's token: the run is the operator's to start, and a client
// follows the document until operator.verification.request is that token and
// its result is no longer Running.
//
// A request while a run is in progress is accepted and waits for that run to
// end; a request while another one waits joins it, and answers with its token.
// Only a platform whose verification is switched off refuses one — 409,
// because the run it asks for would never come.
func (a *API) operatorVerify(w http.ResponseWriter, r *http.Request) {
	if !a.operatorReady(w) {
		return
	}
	// A request says nothing beyond itself; a body that is sent must be empty.
	var body struct{}
	if !decodeOptional(w, r, &body) {
		return
	}
	out, err := a.op.RequestVerification(r.Context())
	switch {
	case errors.Is(err, operator.ErrVerificationDisabled), k8s.IsConflict(err):
		http.Error(w, err.Error(), http.StatusConflict)
	case k8s.IsForbidden(err):
		http.Error(w, "portal-api may not write the operator's resource — update the zaentrum-operator, whose portal-api Role grants it: "+err.Error(),
			http.StatusServiceUnavailable)
	case err != nil:
		badRequest(w, err.Error())
	default:
		// Who asked, in the log: the request reaches the cluster as
		// portal-api's own service account, so this line is the only record
		// of the person behind it.
		if out.Joined {
			log.Printf("operator: %s asked for a verification; request %s was already waiting and answers it", requester(r), out.Request)
		} else {
			log.Printf("operator: %s asked for a verification: request %s", requester(r), out.Request)
		}
		writeJSON(w, http.StatusAccepted, out)
	}
}

// requester names the caller for the log: the username, else the subject.
func requester(r *http.Request) string {
	p, _ := auth.PrincipalFrom(r.Context())
	switch {
	case p == nil:
		return "an unknown caller"
	case p.Username != "":
		return p.Username
	case p.Subject != "":
		return p.Subject
	}
	return "an unknown caller"
}

func (a *API) instanceScale(w http.ResponseWriter, r *http.Request) {
	if !a.operatorReady(w) {
		return
	}
	var body struct {
		Replicas int `json:"replicas"`
	}
	if !decode(w, r, &body) {
		return
	}
	out, err := a.op.Scale(r.Context(), chi.URLParam(r, "name"), body.Replicas)
	a.instanceWrote(w, out, err)
}

func (a *API) instanceRestart(w http.ResponseWriter, r *http.Request) {
	if !a.operatorReady(w) {
		return
	}
	out, err := a.op.Restart(r.Context(), chi.URLParam(r, "name"))
	a.instanceWrote(w, out, err)
}

// instanceWrote answers a scale or a restart. A workload this namespace does
// not run is 404 — definitive, and a different thing from a refusal, which is
// what "protected" is and stays.
func (a *API) instanceWrote(w http.ResponseWriter, out operator.Write, err error) {
	switch {
	case errors.Is(err, operator.ErrNoWorkload):
		http.Error(w, err.Error(), http.StatusNotFound)
	case err != nil:
		badRequest(w, err.Error())
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

// operatorReady guards the write actions when instance management is unavailable.
func (a *API) operatorReady(w http.ResponseWriter) bool {
	if a.op == nil || !a.op.Available() {
		http.Error(w, "instance management is unavailable (not running in a cluster)", http.StatusServiceUnavailable)
		return false
	}
	return true
}

// ─── reads ───────────────────────────────────────────────────────────────────

// launchpad is the launchpad as the caller may see it: spaces and tiles whose
// audience names none of the caller's roles are left out, server-side.
func (a *API) launchpad(w http.ResponseWriter, r *http.Request) {
	var roles []string
	p, _ := auth.PrincipalFrom(r.Context())
	if p != nil {
		roles = p.Roles
	}
	lp, err := a.reg.Launchpad(r.Context(), roles)
	if err != nil {
		serverError(w, err)
		return
	}
	// The settings space is for admins of the portal's own clients alone
	// (H.C4): an admin signed in through another client gets none.
	if p != nil && p.Admin {
		lp = withSettings(lp, a.addonSetupTiles(r.Context()))
	}
	writeJSON(w, http.StatusOK, lp)
}

// me says who the caller is and whether the console is theirs. isAdmin is the
// gate the admin routes apply — the admin role on a token of one of the
// portal's own clients — so a token that carries the role through another
// client reads false, and client says which one it came through. subject is
// the token's sub, which a username may not be unique enough to stand for,
// and expiresAt (RFC 3339) when the token stops being accepted — null when no
// token stands behind the caller (authentication switched off).
func (a *API) me(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	out := map[string]any{
		"username": "", "subject": "", "roles": []string{}, "isAdmin": false,
		"adminRole": a.cfg.AdminRole, "client": "", "expiresAt": nil,
	}
	if p != nil {
		out["username"] = p.Username
		out["subject"] = p.Subject
		out["roles"] = nonNil(p.Roles)
		out["isAdmin"] = p.Admin
		out["client"] = p.Client
		if !p.Expiry.IsZero() {
			out["expiresAt"] = p.Expiry.UTC().Format(time.RFC3339)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// ─── apps ────────────────────────────────────────────────────────────────────

func (a *API) listApps(w http.ResponseWriter, r *http.Request) {
	apps, err := a.reg.ListApps(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	// An app kept from before whose key breaks the rule is marked, with why,
	// so that an admin deletes it or registers it again under another key.
	for i := range apps {
		if err := appKey(apps[i].Key); err != nil {
			apps[i].KeyFault = badAppKey(apps[i].Key, err) + "; it is used as an app switched off until it is deleted or registered again under a key that holds to the rule"
		}
	}
	writeJSON(w, http.StatusOK, nonNil(apps))
}

// addApp adds an app; a key that is there is refused, and nothing written
// (H.C20).
func (a *API) addApp(w http.ResponseWriter, r *http.Request) {
	var app model.App
	if !decode(w, r, &app) {
		return
	}
	if strings.TrimSpace(app.Key) == "" || strings.TrimSpace(app.Title) == "" {
		badRequest(w, "app requires key and title")
		return
	}
	if why := checkApp(&app); why != "" {
		badRequest(w, why)
		return
	}
	// One kept from before under such a key is changed as any other.
	if reservedOwner(app.Key) {
		badRequest(w, fmt.Sprintf("the key %q is the platform's own: no app is added under it", app.Key))
		return
	}
	if err := a.reg.InsertApp(r.Context(), app); err != nil {
		registryRefused(w, err, rowApp, app.Key)
		return
	}
	writeJSON(w, http.StatusOK, app)
}

// patchApp changes the fields the body holds of a stored app, and keeps every
// other (H.C20).
func (a *API) patchApp(w http.ResponseWriter, r *http.Request) {
	body, ok := patchBody[model.App](w, r)
	if !ok {
		return
	}
	key := chi.URLParam(r, "key")
	// No app is added under a key that breaks the rule of a key, and one
	// kept from before under such a key is not changed: it says why.
	if err := appKey(key); err != nil {
		badRequest(w, badAppKey(key, err))
		return
	}
	var stored model.App
	err := a.reg.PatchApp(r.Context(), key, func(app *model.App) error {
		core := app.Core
		if err := overlay(body, app); err != nil {
			return err
		}
		app.Key, app.Core = key, core
		if strings.TrimSpace(app.Title) == "" {
			return ruleRefusal("app requires title")
		}
		if why := checkApp(app); why != "" {
			return ruleRefusal(why)
		}
		stored = *app
		return nil
	})
	if err != nil {
		registryRefused(w, err, rowApp, key)
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

// checkApp holds an app to the rules of a row as it will be stored, and fills
// what the registry fills: "" where it may be written.
func checkApp(app *model.App) string {
	if err := appKey(app.Key); err != nil {
		return badAppKey(app.Key, err)
	}
	if app.Kind == "" {
		app.Kind = "tool"
	}
	if app.ProxyURL = strings.TrimSpace(app.ProxyURL); app.ProxyURL != "" {
		return proxyAddress(app.ProxyURL)
	}
	return ""
}

// deleteApp deletes an app and its tiles — never a core app, which the
// platform stands on: it can be disabled instead.
func (a *API) deleteApp(w http.ResponseWriter, r *http.Request) {
	key := appKeyOfPath(r)
	if app, err := a.reg.GetApp(r.Context(), key); err == nil && app.Core {
		http.Error(w, coreRefusal("app", key, "disable it instead"), http.StatusConflict)
		return
	}
	a.handleDelete(w, a.reg.DeleteApp(r.Context(), key), rowApp, key)
}

// appKeyOfPath is the app's key a route names, decoded. The router matches
// a path that holds an escaped '/' on the path as it was sent, and its key is
// then still escaped: "a%2Fb" for the key "a/b". Such a key breaks the rule
// of a key (R.C29), and is decoded here so that an admin can delete an app
// kept from before under it. Any other path the router read decoded already.
func appKeyOfPath(r *http.Request) string {
	key := chi.URLParam(r, "key")
	if r.URL.RawPath != "" {
		if decoded, err := url.PathUnescape(key); err == nil {
			return decoded
		}
	}
	return key
}

// coreRefusal says why a core entry stays.
func coreRefusal(kind, key, instead string) string {
	return fmt.Sprintf("%s %q is a core entry of the platform and cannot be deleted — %s", kind, key, instead)
}

// ─── UI extensions ─────────────────────────────────────────────────────────

// slotExtensions serves the enabled contributions for one slot (product-app
// read path — any signed-in user). A row written before the slot rules that
// breaks them is not served (servable). A row an addon owns is left out for an
// account with a rating cap or limited to some libraries, as its
// contributions are (person): an addon can't hold what it offers to either.
func (a *API) slotExtensions(w http.ResponseWriter, r *http.Request) {
	exts, err := a.reg.ListExtensionsForSlot(r.Context(), chi.URLParam(r, "slot"))
	if err != nil {
		serverError(w, err)
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	limited := p == nil || p.RatingCapped || p.LibraryLimited
	out := make([]model.Extension, 0, len(exts))
	for _, e := range exts {
		if limited && e.Addon != "" {
			continue
		}
		if e, ok := servable(e); ok {
			out = append(out, e)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// The extension routes take an admin, who manages every row, or an addon's
// service account, which manages its own addon's rows and nothing else: rows
// keyed <addon>.<name> that carry its addon, that no one else owns, of an
// addon installed here — and whose actions lead to its own API. An addon
// writing another's rows, or a row an admin made by hand, is refused.

// extensionCaller is the addon a caller of the extension routes writes for —
// "" for an admin — and false for a caller who is neither.
func extensionCaller(r *http.Request) (addon string, ok bool) {
	p, _ := auth.PrincipalFrom(r.Context())
	switch {
	case p == nil:
		return "", false
	case p.Admin:
		return "", true
	case p.Addon != "":
		return p.Addon, true
	}
	return "", false
}

// errNotTheAddons refuses an addon a row that is not its own.
type errNotTheAddons struct{ msg string }

func (e *errNotTheAddons) Error() string { return e.msg }

func notTheAddons(format string, args ...any) error {
	return &errNotTheAddons{msg: "forbidden: " + fmt.Sprintf(format, args...)}
}

// addonMayWrite checks that row is addon's to write.
func (a *API) addonMayWrite(ctx context.Context, addon string, row model.Extension) error {
	switch {
	case row.Addon != "" && row.Addon != addon:
		return notTheAddons("this token is addon %q's, and the row names addon %q — an addon writes its own rows", addon, row.Addon)
	case !strings.HasPrefix(row.Key, addon+"."):
		return notTheAddons("addon %q's rows are keyed %s.<name>; %q is not", addon, addon, row.Key)
	}
	switch existing, err := a.reg.GetExtension(ctx, row.Key); {
	case err == nil && existing.Addon != addon:
		return notTheAddons("row %q is not addon %q's — it belongs to %s", row.Key, addon, ownerOf(existing))
	case err != nil && !errors.Is(err, store.ErrNotFound):
		return err
	}
	switch _, err := a.reg.GetApp(ctx, addon); {
	case errors.Is(err, store.ErrNotFound):
		return notTheAddons("addon %q is not installed on this instance — an admin adds it in settings → addons; its service account then keeps its own rows", addon)
	case err != nil:
		return err
	}
	return nil
}

func ownerOf(e *model.Extension) string {
	if e.Addon == "" {
		return "no addon: an admin made it"
	}
	return "addon " + strconv.Quote(e.Addon)
}

// extensionRefused answers a refused write: 403 for a row that is not the
// caller's, 500 for a registry that did not answer.
func extensionRefused(w http.ResponseWriter, err error) {
	var nt *errNotTheAddons
	if errors.As(err, &nt) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	serverError(w, err)
}

func (a *API) listExtensions(w http.ResponseWriter, r *http.Request) {
	addon, ok := extensionCaller(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	exts, err := a.reg.ListExtensions(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	if addon != "" {
		own := exts[:0:0]
		for _, e := range exts {
			if e.Addon == addon {
				own = append(own, e)
			}
		}
		exts = own
	}
	writeJSON(w, http.StatusOK, nonNil(exts))
}

// addExtension writes a slot row by its key (POST). For an admin it adds one,
// and a key that is there is refused (H.C20); an addon's service account
// keeps its own rows by their keys, whole, as slot rows promise addons.
func (a *API) addExtension(w http.ResponseWriter, r *http.Request) {
	var e model.Extension
	if !decode(w, r, &e) {
		return
	}
	addon, ok := extensionCaller(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if strings.TrimSpace(e.Key) == "" {
		badRequest(w, "extension requires key")
		return
	}
	if strings.TrimSpace(e.Slot) == "" {
		badRequest(w, "extension requires slot")
		return
	}
	actions := ""
	if addon != "" {
		if err := a.addonMayWrite(r.Context(), addon, e); err != nil {
			extensionRefused(w, err)
			return
		}
		e.Addon, actions = addon, proxyPath(addon)
	}
	e, err := checkSlot(e, a.instanceOrigins(r), actions)
	if err != nil {
		badRequest(w, "extension "+err.Error())
		return
	}
	write := a.reg.InsertExtension
	if addon != "" {
		write = a.reg.UpsertExtension
	}
	if err := write(r.Context(), e); err != nil {
		registryRefused(w, err, rowSlot, e.Key)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// patchExtension changes the fields the body holds of a stored slot row, and
// keeps every other (H.C20). An addon's service account changes its own.
func (a *API) patchExtension(w http.ResponseWriter, r *http.Request) {
	body, ok := patchBody[model.Extension](w, r)
	if !ok {
		return
	}
	addon, ok := extensionCaller(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	key := chi.URLParam(r, "key")
	// An addon is refused a row that is not its own before it is told
	// whether there is one.
	if addon != "" {
		var asked model.Extension
		if err := overlay(body, &asked); err != nil {
			badRequest(w, "invalid json: "+err.Error())
			return
		}
		asked.Key = key
		if err := a.addonMayWrite(r.Context(), addon, asked); err != nil {
			extensionRefused(w, err)
			return
		}
	}
	origins := a.instanceOrigins(r)
	var stored model.Extension
	err := a.reg.PatchExtension(r.Context(), key, func(e *model.Extension) error {
		if addon != "" && e.Addon != addon {
			return notTheAddons("row %q is not addon %q's — it belongs to %s", key, addon, ownerOf(e))
		}
		if err := overlay(body, e); err != nil {
			return err
		}
		e.Key = key
		if strings.TrimSpace(e.Slot) == "" {
			return ruleRefusal("extension requires slot")
		}
		actions := ""
		if addon != "" {
			e.Addon, actions = addon, proxyPath(addon)
		}
		checked, err := checkSlot(*e, origins, actions)
		if err != nil {
			return ruleRefusal("extension " + err.Error())
		}
		*e, stored = checked, checked
		return nil
	})
	var nt *errNotTheAddons
	switch {
	case errors.As(err, &nt):
		extensionRefused(w, err)
	case err != nil:
		registryRefused(w, err, rowSlot, key)
	default:
		writeJSON(w, http.StatusOK, stored)
	}
}

func (a *API) deleteExtension(w http.ResponseWriter, r *http.Request) {
	addon, ok := extensionCaller(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	key := chi.URLParam(r, "key")
	if addon != "" {
		existing, err := a.reg.GetExtension(r.Context(), key)
		switch {
		case errors.Is(err, store.ErrNotFound):
			http.Error(w, thereIsNo(rowSlot, key), http.StatusNotFound)
			return
		case err != nil:
			serverError(w, err)
			return
		case existing.Addon != addon || !strings.HasPrefix(key, addon+"."):
			extensionRefused(w, notTheAddons("row %q is not addon %q's — it belongs to %s", key, addon, ownerOf(existing)))
			return
		}
	}
	a.handleDelete(w, a.reg.DeleteExtension(r.Context(), key), rowSlot, key)
}

// ─── spaces ──────────────────────────────────────────────────────────────────

func (a *API) listSpaces(w http.ResponseWriter, r *http.Request) {
	spaces, err := a.reg.ListSpaces(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNil(spaces))
}

// addSpace adds a space; a key that is there is refused (H.C20).
func (a *API) addSpace(w http.ResponseWriter, r *http.Request) {
	var sp model.Space
	if !decode(w, r, &sp) {
		return
	}
	if strings.TrimSpace(sp.Key) == "" || strings.TrimSpace(sp.Title) == "" {
		badRequest(w, "space requires key and title")
		return
	}
	if isSettingsKey(sp.Key) {
		badRequest(w, settingsRefusal)
		return
	}
	var err error
	if sp.Audience, err = cleanAudience(sp.Audience); err != nil {
		badRequest(w, "space "+err.Error())
		return
	}
	spaces, err := a.reg.ListSpaces(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	// A key that is there is answered as one, whatever else the body says.
	if !slices.ContainsFunc(spaces, func(s model.Space) bool { return s.Key == sp.Key }) {
		if why := spaceRefusal(spaces, sp); why != "" {
			badRequest(w, why)
			return
		}
	}
	if err := a.reg.InsertSpace(r.Context(), sp); err != nil {
		registryRefused(w, err, rowSpace, sp.Key)
		return
	}
	a.answerSpace(w, r, sp.Key)
}

// patchSpace changes the fields the body holds of a stored space, and keeps
// every other (H.C20).
func (a *API) patchSpace(w http.ResponseWriter, r *http.Request) {
	body, ok := patchBody[model.Space](w, r)
	if !ok {
		return
	}
	key := chi.URLParam(r, "key")
	if isSettingsKey(key) {
		badRequest(w, settingsRefusal)
		return
	}
	err := a.reg.PatchSpace(r.Context(), key, func(sp *model.Space) error {
		name := sp.Title
		if err := overlay(body, sp); err != nil {
			return err
		}
		sp.Key = key
		if strings.TrimSpace(sp.Title) == "" {
			return ruleRefusal("space requires title")
		}
		// A name sent along unchanged is not held to the rule (H.C12).
		if why := spaceNameRefusal(sp.Title); why != "" && sp.Title != name {
			return ruleRefusal(why)
		}
		var err error
		if sp.Audience, err = cleanAudience(sp.Audience); err != nil {
			return ruleRefusal("space " + err.Error())
		}
		return nil
	})
	if err != nil {
		registryRefused(w, err, rowSpace, key)
		return
	}
	a.answerSpace(w, r, key)
}

// answerSpace answers with a space as stored — an audience the request left
// out is the one kept.
func (a *API) answerSpace(w http.ResponseWriter, r *http.Request, key string) {
	stored, err := a.reg.GetSpace(r.Context(), key)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

// deleteSpace deletes a space and every tile in it — never a core space.
func (a *API) deleteSpace(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if sp, err := a.reg.GetSpace(r.Context(), key); err == nil && sp.Core {
		http.Error(w, coreRefusal("space", key, "the seed and every addon place their tiles there; rename or reorder it instead"), http.StatusConflict)
		return
	}
	a.handleDelete(w, a.reg.DeleteSpace(r.Context(), key), rowSpace, key)
}

// ─── tiles ───────────────────────────────────────────────────────────────────

// listTiles answers every tile, or with space the tiles of that space alone
// (H.C20).
func (a *API) listTiles(w http.ResponseWriter, r *http.Request) {
	tiles, err := a.reg.ListTiles(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	if space := r.URL.Query().Get("space"); space != "" {
		tiles = slices.DeleteFunc(tiles, func(t model.Tile) bool { return t.SpaceKey != space })
	}
	writeJSON(w, http.StatusOK, nonNil(tiles))
}

// addTile adds a tile; a key that is there is refused (H.C20).
func (a *API) addTile(w http.ResponseWriter, r *http.Request) {
	var t model.Tile
	if !decode(w, r, &t) {
		return
	}
	if strings.TrimSpace(t.Key) == "" {
		badRequest(w, "tile requires key")
		return
	}
	if why := checkTile(t); why != "" {
		badRequest(w, why)
		return
	}
	var err error
	if t.Audience, err = cleanAudience(t.Audience); err != nil {
		badRequest(w, "tile "+err.Error())
		return
	}
	if err := a.reg.InsertTile(r.Context(), t); err != nil {
		registryRefused(w, err, rowTile, t.Key)
		return
	}
	a.answerTile(w, r, t.Key)
}

// patchTile changes the fields the body holds of a stored tile, and keeps
// every other, its title, app and space among them (H.C20).
func (a *API) patchTile(w http.ResponseWriter, r *http.Request) {
	body, ok := patchBody[model.Tile](w, r)
	if !ok {
		return
	}
	key := chi.URLParam(r, "key")
	err := a.reg.PatchTile(r.Context(), key, func(t *model.Tile) error {
		if err := overlay(body, t); err != nil {
			return err
		}
		t.Key = key
		if why := checkTile(*t); why != "" {
			return ruleRefusal(why)
		}
		var err error
		if t.Audience, err = cleanAudience(t.Audience); err != nil {
			return ruleRefusal("tile " + err.Error())
		}
		return nil
	})
	if err != nil {
		registryRefused(w, err, rowTile, key)
		return
	}
	a.answerTile(w, r, key)
}

// answerTile answers with a tile as stored — an audience the request left out
// is the one kept.
func (a *API) answerTile(w http.ResponseWriter, r *http.Request, key string) {
	stored, err := a.reg.GetTile(r.Context(), key)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

// Audience limits: generous for a realm's roles, small enough to render.
const (
	maxAudience     = 32
	maxAudienceRole = 255
)

// cleanAudience reads an audience as an admin wrote it: realm role names,
// trimmed, each once. nil — the request left it out — stays nil, and the
// store keeps what it has; an empty list is everyone signed in.
func cleanAudience(in []string) ([]string, error) {
	if in == nil {
		return nil, nil
	}
	out := []string{}
	for _, role := range in {
		role = strings.TrimSpace(role)
		switch {
		case role == "":
			continue
		case len(role) > maxAudienceRole || hasControl(role) || strings.ContainsAny(role, " ,"):
			return nil, fmt.Errorf("audience: %q is no realm role name", role)
		case !slices.Contains(out, role):
			out = append(out, role)
		}
	}
	if len(out) > maxAudience {
		return nil, fmt.Errorf("audience: at most %d roles", maxAudience)
	}
	return out, nil
}

func (a *API) deleteTile(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	a.handleDelete(w, a.reg.DeleteTile(r.Context(), key), rowTile, key)
}

// checkTile holds a tile to the rules of a row as it will be stored: "" where
// it may be written.
func checkTile(t model.Tile) string {
	if strings.TrimSpace(t.Title) == "" || strings.TrimSpace(t.AppKey) == "" || strings.TrimSpace(t.SpaceKey) == "" {
		return "tile requires title, appKey and spaceKey"
	}
	if t.Open != "" && t.Open != "inline" && t.Open != "newtab" {
		return `tile open must be "inline", "newtab", or empty`
	}
	return ""
}

// ─── helpers ─────────────────────────────────────────────────────────────────

// handleDelete answers a removal of the registry's row of key; row is one of
// rowApp, rowSpace, rowTile and rowSlot.
func (a *API) handleDelete(w http.ResponseWriter, err error, row, key string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, thereIsNo(row, key), http.StatusNotFound)
	case errors.Is(err, store.ErrCore):
		_, kind, _ := strings.Cut(row, " ")
		http.Error(w, coreRefusal(kind, key, "the platform stands on it"), http.StatusConflict)
	case err != nil:
		serverError(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		badRequest(w, "invalid json: "+err.Error())
		return false
	}
	return true
}

// decodeOptional reads a body a caller may leave out entirely — an empty body
// leaves dst as it was. Anything actually sent must still parse, unknown
// fields and all: "optional" is about the body, not about its contents.
func decodeOptional(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		badRequest(w, "invalid json: "+err.Error())
		return false
	}
	return true
}

// ─── debug: container logs ─────────────────────────────────────────────────────

// debugPods lists the namespace's pods + their container names for the log
// viewer's selector. Empty list when not in-cluster (dev / appliance).
func (a *API) debugPods(w http.ResponseWriter, r *http.Request) {
	if !a.op.Available() {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	pods, err := a.op.LogPods(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pods)
}

// debugLogs returns a pod container's recent logs (secrets redacted) as text.
// Query: pod (required), container, tail (lines), since (seconds) or
// sinceTime (RFC 3339, to the nanosecond — a follower asks for the lines
// after the last one it has).
//
// A pod this namespace does not run is 404 — definitive, as for a workload
// the console does not run — and a read the apiserver refuses as asked — a
// container the pod does not run, none named for a pod of several, a name
// that is no Kubernetes name, a time that is none — is 400 in the
// apiserver's words. Neither is the server failing.
func (a *API) debugLogs(w http.ResponseWriter, r *http.Request) {
	if !a.op.Available() {
		http.Error(w, "log viewer is unavailable (not running in a cluster)", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	pod := strings.TrimSpace(q.Get("pod"))
	if pod == "" {
		badRequest(w, "pod is required")
		return
	}
	tail, _ := strconv.Atoi(q.Get("tail"))
	since, _ := strconv.Atoi(q.Get("since"))
	lq := operator.LogQuery{Pod: pod, Container: q.Get("container"), Tail: tail, Since: since}
	if v := strings.TrimSpace(q.Get("sinceTime")); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			badRequest(w, fmt.Sprintf("sinceTime %q is no RFC 3339 time, e.g. 2026-10-04T06:00:00.123456789Z", v))
			return
		}
		lq.SinceTime = t
	}
	logs, err := a.op.Logs(r.Context(), lq)
	switch {
	case errors.Is(err, operator.ErrBadLogQuery):
		badRequest(w, err.Error())
	case k8s.IsNotFound(err):
		http.Error(w, fmt.Sprintf("no pod %q runs in this namespace", pod), http.StatusNotFound)
	case k8s.IsBadRequest(err):
		msg := k8s.Message(err)
		if msg == "" {
			msg = err.Error()
		}
		badRequest(w, msg)
	case err != nil:
		serverError(w, err)
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(logs))
	}
}

// ─── debug: kafka event tap ────────────────────────────────────────────────────

// kafkaTopology returns the live bus view: prefixed topics, their partitions, the
// consumer groups bound to each, and the tap's own observed activity. Degrades to
// {available:false} when no bus is wired (dev / appliance).
func (a *API) kafkaTopology(w http.ResponseWriter, r *http.Request) {
	if a.tap == nil || !a.tap.Available() {
		writeJSON(w, http.StatusOK, eventtap.Topology{Available: false, Note: "Kafka introspection is unavailable (KAFKA_BROKERS unset)"})
		return
	}
	writeJSON(w, http.StatusOK, a.tap.Topology(r.Context()))
}

// kafkaEvents returns recent observed events (newest first, secrets redacted),
// optionally filtered to ?topic= and capped by ?limit=.
func (a *API) kafkaEvents(w http.ResponseWriter, r *http.Request) {
	if a.tap == nil || !a.tap.Available() {
		writeJSON(w, http.StatusOK, []eventtap.Event{})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	writeJSON(w, http.StatusOK, nonNil(a.tap.Events(q.Get("topic"), limit)))
}

// ─── debug: curated read-only db browser ───────────────────────────────────────

// dbTables lists the curated (whitelisted) tables/views with live row counts.
func (a *API) dbTables(w http.ResponseWriter, r *http.Request) {
	if a.br == nil || !a.br.Available() {
		writeJSON(w, http.StatusOK, []dbbrowse.Table{})
		return
	}
	writeJSON(w, http.StatusOK, a.br.Tables(r.Context()))
}

// dbRows returns a page of a curated table (read-only, secrets masked). Query:
// table (required, must be whitelisted), limit, offset.
func (a *API) dbRows(w http.ResponseWriter, r *http.Request) {
	if a.br == nil || !a.br.Available() {
		http.Error(w, "db browser is unavailable", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("table")) == "" {
		badRequest(w, "table is required")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	page, err := a.br.Rows(r.Context(), q.Get("table"), limit, offset)
	if err != nil {
		if strings.HasPrefix(err.Error(), "unknown table") {
			badRequest(w, err.Error())
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// ─── debug: support bundle ─────────────────────────────────────────────────────

// supportBundle assembles a downloadable diagnostic bundle from the sections the
// caller opted into (?logs=&instances=&kafka=&registry=&config=, each default on,
// set to 0 to omit). Everything is secret-scrubbed twice: per-section (logs use
// the same ScrubSecrets as the live viewer) and once more over the whole
// document as a belt-and-braces net — field by field, never as its encoded
// text (scrubBundle). Never includes DB credentials or bearer tokens.
func (a *API) supportBundle(w http.ResponseWriter, r *http.Request) {
	// Self-cap the whole assembly: the per-container log walk is sequential and
	// each apiserver call can take up to the k8s client's timeout, so bound the
	// total so a slow/large namespace can't hold the request (and its growing
	// in-memory bundle) open indefinitely.
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	q := r.URL.Query()
	// A section is included unless explicitly disabled (?x=0 / ?x=false).
	on := func(k string) bool {
		v := strings.ToLower(strings.TrimSpace(q.Get(k)))
		return v != "0" && v != "false" && v != "off"
	}

	bundle := map[string]any{
		"kind":        "zaentrum-support-bundle",
		"version":     1,
		"generatedAt": time.Now().UTC().Format(time.RFC3339),
	}
	sections := map[string]any{}

	if on("config") {
		sections["config"] = a.configSummary()
	}
	if on("registry") {
		apps, _ := a.reg.ListApps(ctx)
		spaces, _ := a.reg.ListSpaces(ctx)
		tiles, _ := a.reg.ListTiles(ctx)
		sections["registry"] = map[string]any{
			"apps": nonNil(apps), "spaces": nonNil(spaces), "tiles": nonNil(tiles),
		}
	}
	if on("kafka") && a.tap != nil && a.tap.Available() {
		sections["kafka"] = a.tap.Topology(ctx)
	}
	if a.op != nil && a.op.Available() {
		bundle["namespace"] = a.op.Namespace()
		if on("instances") {
			info, _ := a.op.OperatorInfo(ctx)
			inst, _ := a.op.Instances(ctx)
			sections["operator"] = info
			sections["instances"] = nonNil(inst)
		}
		if on("logs") || on("pods") {
			pods, _ := a.op.LogPods(ctx)
			sections["pods"] = nonNil(pods)
			if on("logs") {
				// Each container is byte-capped by operator.Logs (maxLogBytes); this
				// aggregate cap bounds the whole bundle so no combination of pods can
				// exceed portal-api's memory budget.
				const maxBundleLogBytes = 24 << 20 // 24 MiB
				logs := map[string]string{}
				total, truncated := 0, false
			collect:
				for _, p := range pods {
					for _, c := range p.Containers {
						if total >= maxBundleLogBytes {
							truncated = true
							break collect
						}
						txt, err := a.op.Logs(ctx, operator.LogQuery{Pod: p.Pod, Container: c, Tail: 200})
						if err != nil {
							continue
						}
						logs[p.Pod+"/"+c] = txt
						total += len(txt)
					}
				}
				if truncated {
					logs["_note"] = "truncated: support-bundle log size cap reached"
				}
				sections["logs"] = logs
			}
		}
	}
	bundle["sections"] = sections

	safe, err := scrubBundle(bundle)
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="zaentrum-support-bundle.json"`)
	_, _ = w.Write(safe)
}

// scrubBundle is the bundle as it is sent: the whole document redacted once
// more, as a net under each section's own redaction, and indented.
//
// It is redacted as a document, field by field (redact.Document). The text
// rule over the encoded bundle — what this did before — broke the very file
// it was protecting: in a string holding `token="s3cr3t"` it took the escaped
// quote for the end of the value, kept the secret and unbalanced the JSON;
// under a credential-named field it replaced the '[' of an array or a bare
// number with a marker that is no JSON, and kept the array's elements.
func scrubBundle(bundle map[string]any) ([]byte, error) {
	doc, err := redact.JSON(bundle)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(doc, "", "  ")
}

// configSummary returns non-secret runtime configuration for the bundle — never
// the DB user/password or any credential.
func (a *API) configSummary() map[string]any {
	return map[string]any{
		"oidcIssuer":       a.cfg.OIDCIssuer,
		"audience":         a.cfg.Audience,
		"audienceRequired": a.cfg.AudienceRequired,
		"adminRole":        a.cfg.AdminRole,
		"adminClients":     a.cfg.AdminClients,
		"instanceSelector": a.cfg.InstanceSelector,
		"protectedNames":   a.cfg.ProtectedNames,
		"adminStack":       a.cfg.AdminStack,
		"operatorGroup":    a.cfg.OperatorGroup,
		"operatorVersion":  a.cfg.OperatorVersion,
		"operatorPlural":   a.cfg.OperatorPlural,
		"addonPlural":      a.cfg.AddonPlural,
		"kafkaBrokers":     a.cfg.KafkaBrokers,
		"kafkaTopicPrefix": a.cfg.KafkaTopicPrefix,
		// The People page: where and as which client, never its secret; and
		// whether account deletion is set up, never its token.
		"people":           a.peopleMode(),
		"peopleClientId":   a.cfg.PeopleClientID,
		"peopleKeycloak":   a.cfg.PeopleKeycloakURL,
		"peopleRealm":      a.cfg.PeopleRealm,
		"inviteTtl":        a.cfg.InviteTTL.String(),
		"passwordPolicy":   a.cfg.PasswordPolicy,
		"accountDeletion":  a.cfg.AccountDeletionToken != "",
		"chinoDataCleanup": a.chino != nil,
		"noticeRetention":  a.noticeRetention().String(),
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func badRequest(w http.ResponseWriter, msg string) {
	http.Error(w, msg, http.StatusBadRequest)
}

func serverError(w http.ResponseWriter, err error) {
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

// nonNil renders an empty slice as [] rather than null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
