// Package config reads the portal-api runtime configuration from the
// environment. Blank optional values disable the corresponding feature.
package config

import (
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/mail"
)

type Config struct {
	// HTTP
	Port string // SERVER_PORT / PORT (default 8080)

	// Database. DatabaseURL is a libpq/pgx DSN or URL; user/password override
	// when non-empty (parity with the katalog-manager store).
	DatabaseURL      string // PG_URL / DATABASE_URL
	DatabaseUser     string // DATABASE_USER
	DatabasePassword string // DATABASE_PASSWORD

	// Auth (bearer JWT, issuer-only MVP — audience optional).
	OIDCIssuer       string // OIDC_ISSUER
	Audience         string // OIDC_AUDIENCE (default "chino")
	AudienceRequired bool   // OIDC_AUDIENCE_REQUIRED (default false → issuer-only)
	AuthDisabled     bool   // AUTH_DISABLED (default false)

	// Realm role that authorizes registry writes (settings admin).
	AdminRole string // PORTAL_ADMIN_ROLE (default "zaentrum-admin")

	// Realm role an addon's service account carries to self-register its UI
	// extensions (in addition to a human admin). Separate from AdminRole so an
	// addon can manage only its extension seam, not the whole registry.
	AddonRole string // PORTAL_ADDON_ROLE (default "zaentrum-addon")

	// CLIClientID is the OIDC client a CLI signs in as, advertised in the CLI
	// discovery document next to OIDCIssuer. Its own client, not the portal's:
	// a CLI is a public client on a device with no browser redirect, so it
	// needs the device grant, which the portal's browser client does not. An
	// operator who registers it under another name points this at it.
	CLIClientID string // PORTAL_CLI_CLIENT_ID (default "zae")

	// AdminClients are the OIDC clients whose tokens may carry AdminRole into
	// admin requests: the portal's own browser client and the CLI's. The
	// issuer signs tokens for every client of its realm — the media apps, the
	// TV and phone clients, service accounts — and an admin who signed in to
	// any of them carries the role there too; only these count. Unset, it is
	// zaentrum-web (the bundled realm's portal client) and CLIClientID. A
	// deployment whose portal signs in as another client — a shared realm with
	// per-instance clients — names it here.
	AdminClients []string // PORTAL_ADMIN_CLIENTS (default "zaentrum-web,<CLIClientID>")

	// Operator / instances console.
	InstanceSelector string   // PORTAL_INSTANCE_SELECTOR — label filter for listed deployments (default "" = all in ns)
	ProtectedNames   []string // PORTAL_PROTECT — deployments the UI must not scale/restart (default postgres,kafka,valkey,keycloak)
	// AdminStack are the workloads the admin console itself runs on: the
	// console never scales one to zero — nothing would be left to scale it
	// back up from — nor restarts one whose old pod stops before the new one
	// is ready.
	AdminStack      []string // PORTAL_ADMIN_STACK (default portal-api,zaentrum-portal,keycloak,postgres,katalog-manager-api)
	OperatorGroup   string   // PORTAL_OPERATOR_GROUP (default zaentrum.io)
	OperatorVersion string   // PORTAL_OPERATOR_VERSION (default v1alpha1)
	OperatorPlural  string   // PORTAL_OPERATOR_PLURAL (default zaentrums)
	// Chart addons: one ZaentrumAddon per addon, in the same group/version.
	AddonPlural string // PORTAL_ADDON_PLURAL (default zaentrumaddons)

	// Kafka event tap (admin debug console). Empty brokers disables it.
	KafkaBrokers     string // KAFKA_BROKERS (comma-separated bootstrap list)
	KafkaCertDir     string // KAFKA_TLS_DIR / KAFKA_CERT_DIR — optional mTLS material (user.crt/user.key/ca.crt)
	KafkaTopicPrefix string // KAFKA_TOPIC_PREFIX (default "stube.")

	// ChinoPublicURL, when set (subdomain-routed deployments), upgrades the
	// chino app's seed-default base_url ("/chino/") to this absolute URL at
	// boot. Registry values an admin already edited are never touched.
	ChinoPublicURL string // CHINO_PUBLIC_URL

	// KatalogManagerURL is katalog-manager's in-cluster address, which the
	// setup checklist reads the catalog from — with the admin's own bearer.
	// Its first DNS label is the catalog's Deployment, which says where the
	// library is read. Set to "-" for none: the catalog's steps then read
	// unknown.
	KatalogManagerURL string // PORTAL_KATALOG_MANAGER_URL (default http://katalog-manager-api)

	// KatalogAPIURL is katalog-api's in-cluster address, where a library
	// title is read with the person's own bearer for an addon's section on
	// its page (chapter 19, 19.4.1). "-" for none: then no section is
	// answered.
	KatalogAPIURL string // PORTAL_KATALOG_API_URL (default http://katalog-api)

	// People: the People page manages the platform's own realm through its
	// people client — a confidential client that may view, query and manage
	// the realm's users and nothing else — reached in-cluster at
	// PeopleKeycloakURL. With no client id, people live in an identity
	// provider the platform does not manage (external identity), and the
	// page says so and links there (PeopleManageURL, else the issuer's
	// Keycloak admin console when the issuer is a Keycloak realm). A client
	// id without its secret: the page says it is not set up.
	PeopleKeycloakURL  string   // PORTAL_PEOPLE_KEYCLOAK_URL (e.g. http://keycloak:80/auth)
	PeopleRealm        string   // PORTAL_PEOPLE_REALM (default zaentrum)
	PeopleClientID     string   // PORTAL_PEOPLE_CLIENT_ID
	PeopleClientSecret string   // PORTAL_PEOPLE_CLIENT_SECRET
	PeopleManageURL    string   // PORTAL_PEOPLE_MANAGE_URL
	PeopleHidden       []string // PORTAL_PEOPLE_HIDDEN — the platform's own accounts, not people (default zaentrum-verify)
	// UserRole is the realm role every person holds; AdminRole makes one an
	// admin.
	UserRole string // PORTAL_USER_ROLE (default zaentrum-user)
	// PasswordPolicy is the realm's password policy, in Keycloak's syntax,
	// for the invite page's hint and a check before Keycloak's own.
	PasswordPolicy string // PORTAL_PASSWORD_POLICY (default length(8))
	// InviteTTL is how long an invite link holds.
	InviteTTL time.Duration // PORTAL_INVITE_TTL (default 168h)
	// AccountDeletionToken is what chino-api shows to delete the signed-in
	// person's account (DELETE /api/portal/me, after it deleted their data),
	// and what portal-api shows chino-api to delete the data of someone an
	// admin deletes (at ChinoAPIURL). Empty: no account deletion from the
	// apps, and an admin's delete leaves chino's data of the person. CLI
	// discovery reads chino-api's capability descriptor at ChinoAPIURL too,
	// without the token and without a sign-in; empty, it offers none of
	// chino's commands.
	AccountDeletionToken string // PORTAL_ACCOUNT_DELETION_TOKEN
	ChinoAPIURL          string // PORTAL_CHINO_API_URL (e.g. http://chino-api)

	// NoticeRetention is how long a notice an addon posted is kept, read or
	// not: older ones are swept every hour.
	NoticeRetention time.Duration // PORTAL_NOTICE_RETENTION (default 2160h — 90 days)

	// Mail is the SMTP server portal-api sends the platform's mail through,
	// as the operator gives it from spec.mail of the platform's resource, the
	// password from the Secret spec.mail.secretName names. Without a server
	// or a sender no mail is sent.
	//
	//	Host        PORTAL_MAIL_HOST
	//	Port        PORTAL_MAIL_PORT (default 587 with starttls, 465 with tls, 25 with none)
	//	Encryption  PORTAL_MAIL_ENCRYPTION: starttls, tls or none (default starttls)
	//	From        PORTAL_MAIL_FROM: the sender's address
	//	FromName    PORTAL_MAIL_FROM_NAME (default zaentrum)
	//	AlertsTo    PORTAL_MAIL_ALERTS_TO: further addresses for alert mail, comma-separated
	//	Username    PORTAL_MAIL_USERNAME, from spec.mail.user: absent or empty, there is no sign-in
	//	Password    PORTAL_MAIL_PASSWORD, from the Secret, as it is given (not trimmed)
	Mail mail.Settings
	// MailSecret is the name of the Secret PORTAL_MAIL_PASSWORD comes from,
	// so that portal-api can tell a password that changed without reading
	// any Secret.
	MailSecret string // PORTAL_MAIL_SECRET
	// PublicURL is the platform's public address, which the links in a mail
	// start with; its host names the platform in a mail. A pass names its
	// origin as its issuer. The operator always gives it, mail or not.
	PublicURL string // PORTAL_PUBLIC_URL

	// PassKeyFile is the file of the key portal-api signs an addon's passes
	// with (chapter 19, 19.4.2): an ECDSA key on P-256 in PEM, from the
	// platform's Secret, mounted, so that a key replaced there reaches a
	// running replica. Without it portal-api signs no pass.
	PassKeyFile string // PORTAL_PASS_KEY_FILE

	// AutomationsEnabled is the runner's switch (spec.automations.enabled,
	// R.C41), off without the variable.
	AutomationsEnabled bool // PORTAL_AUTOMATIONS_ENABLED
	// TimeZone is the zone the automations' schedules are read in, by its name in
	// the time zone database; UTC without it.
	TimeZone string // PORTAL_TIME_ZONE
	// RunsKeptDays is how long the automations' runs are kept after their end
	// (spec.automations.runsKeptDays): 7 to 365, 90 without the variable.
	RunsKeptDays int // PORTAL_AUTOMATIONS_RUNS_KEPT_DAYS
	// AutomationsGroup is the consumer group the runner reads the facts of the
	// bus in, one for all portal-apis of an installation.
	AutomationsGroup string // PORTAL_AUTOMATIONS_GROUP
}

// The least, the most and the usual of RunsKeptDays.
const (
	LeastRunsKeptDays, MostRunsKeptDays = 7, 365
	usualRunsKeptDays                   = 90
)

func env(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func envDefault(def string, keys ...string) string {
	if v := env(keys...); v != "" {
		return v
	}
	return def
}

func envBool(def bool, keys ...string) bool {
	v := env(keys...)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

// normalizeDSN makes a Spring/JDBC-style datasource URL pgx-friendly: it strips
// a leading `jdbc:` and, when no sslmode is given, defaults to `disable` (the
// in-cluster demo Postgres is plaintext; a TLS deployment sets sslmode itself).
func normalizeDSN(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "jdbc:")
	if s == "" {
		return s
	}
	if (strings.HasPrefix(s, "postgres://") || strings.HasPrefix(s, "postgresql://")) && !strings.Contains(s, "sslmode=") {
		sep := "?"
		if strings.Contains(s, "?") {
			sep = "&"
		}
		s += sep + "sslmode=disable"
	}
	return s
}

// Load reads configuration from the process environment.
func Load() Config {
	cliClient := envDefault("zae", "PORTAL_CLI_CLIENT_ID")
	return Config{
		Port:             envDefault("8080", "SERVER_PORT", "PORT"),
		DatabaseURL:      normalizeDSN(env("PG_URL", "DATABASE_URL", "SPRING_DATASOURCE_URL")),
		DatabaseUser:     env("DATABASE_USER", "SPRING_DATASOURCE_USERNAME"),
		DatabasePassword: env("DATABASE_PASSWORD", "SPRING_DATASOURCE_PASSWORD"),

		OIDCIssuer:       env("OIDC_ISSUER", "SPRING_SECURITY_OAUTH2_RESOURCESERVER_JWT_ISSUER_URI"),
		Audience:         envDefault("chino", "OIDC_AUDIENCE"),
		AudienceRequired: envBool(false, "OIDC_AUDIENCE_REQUIRED"),
		AuthDisabled:     envBool(false, "AUTH_DISABLED"),

		AdminRole:    envDefault("zaentrum-admin", "PORTAL_ADMIN_ROLE"),
		AddonRole:    envDefault("zaentrum-addon", "PORTAL_ADDON_ROLE"),
		CLIClientID:  cliClient,
		AdminClients: adminClients(os.Getenv("PORTAL_ADMIN_CLIENTS"), cliClient),

		InstanceSelector: env("PORTAL_INSTANCE_SELECTOR"),
		ProtectedNames:   splitCSV(envDefault("postgres,kafka,valkey,keycloak", "PORTAL_PROTECT")),
		AdminStack:       splitCSV(envDefault("portal-api,zaentrum-portal,keycloak,postgres,katalog-manager-api", "PORTAL_ADMIN_STACK")),
		OperatorGroup:    envDefault("zaentrum.io", "PORTAL_OPERATOR_GROUP"),
		OperatorVersion:  envDefault("v1alpha1", "PORTAL_OPERATOR_VERSION"),
		OperatorPlural:   envDefault("zaentrums", "PORTAL_OPERATOR_PLURAL"),
		AddonPlural:      envDefault("zaentrumaddons", "PORTAL_ADDON_PLURAL"),

		KafkaBrokers:     env("KAFKA_BROKERS"),
		KafkaCertDir:     env("KAFKA_TLS_DIR", "KAFKA_CERT_DIR"),
		KafkaTopicPrefix: envDefault("stube.", "KAFKA_TOPIC_PREFIX"),

		ChinoPublicURL: env("CHINO_PUBLIC_URL"),

		KatalogManagerURL: katalogManagerURL(envDefault("http://katalog-manager-api", "PORTAL_KATALOG_MANAGER_URL")),
		KatalogAPIURL:     katalogManagerURL(envDefault("http://katalog-api", "PORTAL_KATALOG_API_URL")),

		PeopleKeycloakURL:  env("PORTAL_PEOPLE_KEYCLOAK_URL"),
		PeopleRealm:        envDefault("zaentrum", "PORTAL_PEOPLE_REALM"),
		PeopleClientID:     env("PORTAL_PEOPLE_CLIENT_ID"),
		PeopleClientSecret: env("PORTAL_PEOPLE_CLIENT_SECRET"),
		PeopleManageURL:    env("PORTAL_PEOPLE_MANAGE_URL"),
		PeopleHidden:       splitCSV(envDefault("zaentrum-verify", "PORTAL_PEOPLE_HIDDEN")),
		UserRole:           envDefault("zaentrum-user", "PORTAL_USER_ROLE"),
		PasswordPolicy:     envDefault("length(8)", "PORTAL_PASSWORD_POLICY"),
		InviteTTL:          envDuration(7*24*time.Hour, "PORTAL_INVITE_TTL"),

		AccountDeletionToken: env("PORTAL_ACCOUNT_DELETION_TOKEN"),
		ChinoAPIURL:          env("PORTAL_CHINO_API_URL"),

		NoticeRetention: envDuration(90*24*time.Hour, "PORTAL_NOTICE_RETENTION"),

		Mail: mail.Settings{
			Host:       env("PORTAL_MAIL_HOST"),
			Port:       envPort("PORTAL_MAIL_PORT"),
			Encryption: strings.ToLower(env("PORTAL_MAIL_ENCRYPTION")),
			From:       env("PORTAL_MAIL_FROM"),
			FromName:   env("PORTAL_MAIL_FROM_NAME"),
			AlertsTo:   splitCSV(os.Getenv("PORTAL_MAIL_ALERTS_TO")),
			Username:   env("PORTAL_MAIL_USERNAME"),
			Password:   os.Getenv("PORTAL_MAIL_PASSWORD"),
		},
		MailSecret: env("PORTAL_MAIL_SECRET"),
		PublicURL:  env("PORTAL_PUBLIC_URL"),

		PassKeyFile: env("PORTAL_PASS_KEY_FILE"),

		AutomationsEnabled: envBool(false, "PORTAL_AUTOMATIONS_ENABLED"),
		TimeZone:           env("PORTAL_TIME_ZONE"),
		RunsKeptDays:       runsKeptDays(env("PORTAL_AUTOMATIONS_RUNS_KEPT_DAYS")),
		AutomationsGroup:   envDefault("portal-automations", "PORTAL_AUTOMATIONS_GROUP"),
	}
}

// runsKeptDays is the variable's number of days. Of one that is none from 7 to
// 365 the usual one is taken, so that no typing error has runs deleted early,
// and the log says so.
func runsKeptDays(raw string) int {
	if raw == "" {
		return usualRunsKeptDays
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < LeastRunsKeptDays || n > MostRunsKeptDays {
		log.Printf("automations: PORTAL_AUTOMATIONS_RUNS_KEPT_DAYS %q is no number from %d to %d: runs are kept %d days",
			raw, LeastRunsKeptDays, MostRunsKeptDays, usualRunsKeptDays)
		return usualRunsKeptDays
	}
	return n
}

// envPort is a port from 1 to 65535; anything else is 0, which reads as the
// encryption's default.
func envPort(keys ...string) int {
	n, err := strconv.Atoi(env(keys...))
	if err != nil || n < 1 || n > 65535 {
		return 0
	}
	return n
}

// envDuration is a positive Go duration ("168h"), else def.
func envDuration(def time.Duration, keys ...string) time.Duration {
	d, err := time.ParseDuration(env(keys...))
	if err != nil || d <= 0 {
		return def
	}
	return d
}

// katalogManagerURL is PORTAL_KATALOG_MANAGER_URL as given, or none for "-";
// and PORTAL_KATALOG_API_URL so.
func katalogManagerURL(raw string) string {
	if raw == "-" {
		return ""
	}
	return raw
}

// adminClients is PORTAL_ADMIN_CLIENTS as given — set, even to nothing, it is
// the whole list — or, unset, the portal's own client on the bundled realm and
// the CLI's.
func adminClients(raw, cliClient string) []string {
	if raw != "" {
		return splitCSV(raw)
	}
	out := []string{"zaentrum-web"}
	if cliClient != "" && cliClient != "zaentrum-web" {
		out = append(out, cliClient)
	}
	return out
}

// splitCSV parses a comma-separated list, trimming blanks.
func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
