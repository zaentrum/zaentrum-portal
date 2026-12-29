# zaentrum-portal

the launchpad shell for **zaentrum**, a neutral self-hosted media platform. you log in
once and land on a portal of spaces and tiles; each product (chino for video; tv and musig
planned) is an app you launch from a tile. bring your own server.

built with react + vite + [`@nalet/design-system`](https://github.com/nalet/design-system)
(square, dark, terminal aesthetic). single-page app, served under a configurable base path,
authenticating against any OIDC issuer it discovers at runtime.

## how it works

- **auth** — on load the app fetches `GET /api/config` for the OIDC issuer + web client id,
  then runs an authorization-code + PKCE flow against that issuer (`src/auth/oidc.ts`).
  point it at your own keycloak / identity provider; nothing is baked in at build time.
- **base path** — the SPA is built with a Vite `base` (default `/portal/`). the bundled
  nginx serves it there and 302s the bare host to the launchpad.
- **tiles** — products are siblings on the same origin. launching a tile full-page-navigates
  to that app, which re-uses the shared session (SSO) — no second login.
- **plain http** — at a home address (a private or link-local address, `localhost`, a
  `.local` name) the portal brings the SHA-256 the sign-in needs, which a browser offers
  only on https (`src/lib/plainHttp.ts`). on plain http at any other host it starts no
  sign-in and shows no invite page, only "can't sign in here".
- **one address** — where `PUBLIC_ORIGIN` names an origin whose host is an IPv4 address,
  the web server sends a request for another host to the same path there (302), every
  path but `/healthz` (`docker-entrypoint.d/40-portal-origin.sh`).

## the registry

the apps, the spaces, the tiles and the slot rows, kept in settings → registry and, from
a terminal, with `zae portal apps`, `spaces`, `tiles`, `slots` and `notices`, which
portal-api declares to `zae` (`server/internal/api/registrycommands.go`). both call these
routes:

| route | who | what |
|---|---|---|
| `GET /api/portal/apps`, `/spaces`, `/tiles` | admin | every row; `/tiles?space=<key>` that space's tiles alone |
| `GET /api/portal/extensions` | admin, addon | every slot row; an addon its own |
| `POST /api/portal/apps`, `/spaces`, `/tiles` | admin | adds a row; a key that is there is refused with 409 |
| `POST /api/portal/extensions` | admin, addon | an admin adds a row, 409 for a key that is there; an addon writes its own row by its key, whole |
| `PATCH /api/portal/apps/{key}`, `/spaces/{key}`, `/tiles/{key}`, `/extensions/{key}` | admin; an addon its own slot rows | changes only the fields the body holds; a field left out or `null` is kept, one given empty is emptied; 404 for a key that isn't there |
| `DELETE` of the same | as `PATCH` | removes the row |
| `GET /api/portal/notices` | admin | each addon's notices, counted; `?addon=` one addon's |

A slot row's address is `--link` to `zae portal slots add` and `slots set`, sent as the row's
`url`: `--url` is the instance's address to `zae`.

the registry takes four spaces at most, settings being the fifth on the home page, each
named with one word of eight letters at most, also for a space an addon's manifest brings.
spaces and names kept from before stay: an addon's update whose longer title would rename
its space keeps the stored title.

## people

one account per person. an admin adds the people who use the server in the **people**
console (`/portal/people`) — a list, and a page for each person with the tabs account,
rights and security — gives a child a rating cap, and sends each an invite link by
hand (portal-api can also mail it to the person's address where mail is ready); the person
opens it — no sign-in, they have nothing to sign in with yet — chooses their own password, and signs in
on every app with their username. portal-api does it through the
platform realm's `zaentrum-people` client, which may view, query and manage the realm's
users and nothing else (the platform chart's realm Job keeps it so). with an external
identity provider people live there: the page says so and links to it.

| route | who | what |
|---|---|---|
| `GET /api/portal/people` | admin | everyone (the platform's own accounts aside): `email` (none for an address at the placeholder domain `zaentrum.local`), role, rating cap, enabled, created, their newest invite's state — never its token; `limits` and `librariesText`, what limits them in words, as `zae` prints it; `mode` bundled, external (`manageUrl`) or unavailable (`note`). `?role=admin\|user` and `?status=enabled\|disabled` narrow the list (400 for another value) |
| `POST /api/portal/people` | admin | `{username, displayName, email, role, maxRating, sendInvite}`: an enabled account with no password and the address, if one is given, `zaentrum-user` (+ `zaentrum-admin`); answers the person and their invite link, once, and with `sendInvite` true `mail`: `sent`, `not-set-up`, `no-address` or `failed`, with `mailError` when it failed |
| `PATCH /api/portal/people/{id}` | admin | `displayName`, `email` (empty: the address removed), `role`, `maxRating` (`null`: no cap), `libraries` (ids the catalog names, or the account holds already; `null`: every library; `502` where the catalog does not say which it has), `enabled`; switched off, the open invite is revoked; `onlyLibraries` is `libraries` as `zae` sends it, an empty list for every library. with `ifRole` (`admin` or `user`, the role the caller acted on), nothing is written where the person has another by now: `409` `role_changed`. with `ifLibraries` (the list the caller showed, or `null` for none), nothing is written where the person's list is another by now, compared as a set: `409` `libraries_changed`. without it there is no such condition, as `zae` sends the whole list it was typed |
| `DELETE /api/portal/people/{id}` | admin | chino-api deletes the person's data first, then the account goes, then their invites; where the account's deletion fails, chino-api's deletion is undone (see below) |
| `POST /api/portal/people/{id}/invite` | admin | `{send}`, the body optional: a new link, and older ones stop working; with `send` true, `mail` and `mailError` as for `POST /api/portal/people`, and `email`, the person's address, where they have one |
| `GET /api/portal/people/{id}` | admin | one person as the list has them, with `security`: `lock`, `{set, setAt}` as chino-api answers it to the admin's own bearer, or `null` where chino-api did not say; `secondFactor`, `{set, kinds}`, the kinds of `otp`, `webauthn`, `webauthn-passwordless` and `recovery-authn-codes` the account has, and `text`, those in the tab's words; `password`, `{set}` |
| `DELETE /api/portal/people/{id}/lock` | admin | chino-api clears the person's code, asked with the admin's own bearer; `{id, cleared}`, `cleared` false when none was set; 502 where chino-api did not clear it. with an outside identity provider `{id}` is the account's subject, passed on as it is |
| `DELETE /api/portal/people/{id}/second-factor` | admin | every second factor of the account goes, its password stays, and what is left is read back (502 where one stays); `{id, removed, kinds}`, `removed` false when there was none; 409 for the admin's own account and for one that administers Keycloak |
| `GET /api/portal/invites/{token}` | anyone with the link | `{valid, username, displayName, expiresAt, passwordPolicy}` while it works |
| `POST /api/portal/invites/{token}` | anyone with the link | `{password}`: set (not temporary), required actions cleared, the invite used — once; answers where to sign in |
| `DELETE /api/portal/me` | chino-api | the signed-in person's own account (see below) |
| `GET /api/portal/accounts/{sub}` | chino-api | whether an account is gone (see below) |

in the place of `{id}` these routes take `username:` and a username, as
`/api/portal/people/username:mia`; a value without that start is an id. from a terminal
the page's work is `zae portal people`, `people add`, `people invite`, `people set`,
`people remove`, `people security`, `people clear-code` and `people remove-second-factor`:
portal-api declares them in its capability descriptor
(`server/internal/api/peoplecommands.go`). `people set` sends as `ifRole` the role its
question showed, so a change is not made once the person has another.

a username can move to another account between a question and the change. the changes of
one person — `PATCH` and `DELETE /api/portal/people/{id}`, its `/invite`, `/lock` and
`/second-factor` — take `?ifAccount=` and the id of the account the change is meant for:
where `{id}` is another account's by then, nothing is changed and the answer is `409`
`account_changed`. the ids are compared letter by letter, and the change goes to the id
that was compared. without it there is no such condition. `people invite`, `people set`,
`people remove`, `people clear-code` and `people remove-second-factor` read the person
before they ask and declare `confirm.bind`, so `zae` sends the id it read; a `zae` from
before `bind` sends none.

"admin" is the rule of every console: the admin role on a token of the portal's own
clients. the rules hold whoever asks: the last enabled admin is never demoted, switched
off or deleted; nobody changes their own role or switches themselves off; an account
that holds a `realm-management` role — the first admin — found by its effective roles
(given directly, through a group or through a composite role), is changed in Keycloak's
admin console, not here (the people client could reset its password; the page does not), and
nobody removes their own second factor here; a rating cap is for a user. a rating cap is
the user attribute `max_rating`, an age from 0 to 21, which the viewers' access tokens
carry as the integer claim `max_rating`; no claim, no cap.

**addresses.** a person's address is their account's in the identity provider, optional,
and one address belongs to one account: portal-api refuses one that another account of the
realm has, the platform's own accounts' too, by looking at the realm before it writes.
nothing holds the address between that look and the write; there the realm's own refusal
is the guard, where the realm lets no two users have one address, as the bundled realm
does. Keycloak's refusal of another user's address or username is read by its words, and a
refusal in other words by looking again at who has which. an address at `zaentrum.local`,
the placeholder the realm's import gives the first admin, is no address: it is refused
where it is typed, the routes answer its account without one, and nothing is mailed to
it. an account that administers Keycloak gets its address in Keycloak's console.

**the invite by mail.** with `sendInvite` or `send`, portal-api mails the person their
link while the admin waits, through the mail settings (see mail); the answer still carries
the link. the link in the mail starts with the public address, `PORTAL_PUBLIC_URL`, alone,
never the address the admin reached the portal on. `mail` is `not-set-up` while mail is
not set up, `no-address` for a person without one, and `failed` with `mailError` — the
reason as a refusal of the mail routes: `mail_not_ready`, `mail_password_missing`, a mail
server's code, or, where the platform's resource cannot be read, `platform_read_forbidden`
or `cluster_unexpected_answer` with the cluster's words in `detail`.

| code | status | route | the case |
|---|---|---|---|
| `address_invalid` | 400 | `POST`, `PATCH` | `email` is not one address, or is one the identity provider declines |
| `address_unsupported` | 400 | `POST`, `PATCH` | `email` has accented or non-Latin letters |
| `address_placeholder` | 400 | `POST`, `PATCH` | `email` is at the placeholder domain `zaentrum.local` |
| `address_taken` | 409 | `POST`, `PATCH` | another account has the address |
| `account_changed` | 409 | `PATCH`, `DELETE`, the invite | `{id}` is another account than `ifAccount`; nothing is changed |
| `role_changed` | 409 | `PATCH` | the person has another role than `ifRole`; nothing is written |
| `libraries_changed` | 409 | `PATCH` | the person has another list than `ifLibraries`; nothing is written |

a refusal with a code is as the mail routes' are. the people routes' other refusals are
their sentence as plain text, except on `PATCH`, which answers them with a code too, for
`zae portal people set`; a body that is no JSON, or holds a member `PATCH` does not know,
stays `invalid json: …` as text.

| code, `PATCH` | status | the case |
|---|---|---|
| `people_value_invalid` | 400 | a value that is not taken; `values.field` names the member of the body that holds it, where one does |
| `people_nothing_to_change` | 400 | the body names no value |
| `person_not_found` | 404 | no such person |
| `people_last_admin`, `people_own_account`, `people_provider_admin`, `people_change_not_allowed` | 409 | a rule: the last admin; one's own role or switch; an administrator of the identity provider; an admin role held through a group |
| `people_external`, `people_not_set_up` | 409, 503 | people live in an identity provider; the people client has no secret |
| `people_busy`, `people_client_refused` | 503 | another change still runs; the identity provider refuses the people client |
| `people_libraries_unknown`, `people_value_not_kept`, `people_change_unfinished`, `people_provider_unanswered`, `people_provider_failed` | 502 | the catalog or the identity provider did not do its part |
| `people_change_failed` | 500 | anything else; the log says why |

**invites.** a token is 32 random bytes (base64url); portal-api stores only its SHA-256
(migration 014), with whose account it is for, who made it, until when it holds (7 days,
`PORTAL_INVITE_TTL`) and when it was used. it works once: the password is set and the
invite marked used in one transaction. every link that does not work — unknown, used,
expired, replaced, of an account gone or switched off — gets the same answer. the two
public routes are limited per client address and per token (`429`, `Retry-After`). a
password the realm's policy refuses is answered in words, and the link keeps working.

**deleting an account.** a person deletes their own from the apps: chino-api's
`DELETE /api/v1/me` calls `DELETE /api/portal/me` with the
person's bearer and the account deletion token (`X-Account-Deletion-Token`,
`PORTAL_ACCOUNT_DELETION_TOKEN`), and deletes their data once the account is gone. the account
deleted is the bearer's own; a service account, the last admin, a Keycloak
administrator and an account the People page hides are refused. `204`, and `404`
`{"account":"gone"}`, say that the account is gone for certain: whatever the identity
provider answered the deletion, it is asked for the account after it, and where it answers
that it has no such account, whether it answers at all. `503` is the answer where the
account is still there or that can't be told, and an admin's delete on the People page fails
then too. both routes also answer `503`, with a line in the log, unless the issuer people
sign in with (`OIDC_ISSUER`) ends in `/realms/` and the realm managed here
(`PORTAL_PEOPLE_REALM`): an account of another realm is unknown to this one, not gone. the
operator sets both to the bundled realm. only the realm's name is compared: two identity
providers whose realms have one name are not told apart.

"gone" hangs on the exact words of Keycloak's `404`, `User not found`, as 26.0.7, the
version the platform pins, answers them. a version with other words has every deletion
answered as failed, and no data and no code deleted later: check them before the pin is
raised. the log shows such words once (`keycloak: a 404 to the read of an account says …`).

where chino-api could not delete the data then, it does later, by itself. it asks
`GET /api/portal/accounts/{sub}` first, `{sub}` the account's subject, with the account
deletion token and no bearer, as the person can't sign in any more: `200`
`{"account":"…","state":"gone"}` or `"there"`; `403` without the token; `502` where the
identity provider did not answer of that one account, and `503` where it did not answer,
where no token is set up and with an outside identity provider. a chino-api that does not
ask it deletes as before.

an admin's delete on the People page asks chino-api
(`PORTAL_CHINO_API_URL`) for the person's data first, with the same token.
where the account's deletion then fails, or the account is not gone for certain after it,
the account is looked for once more: gone, it is deleted as any other. else the admin is
answered that failure, and portal-api asks chino-api to undo its deletion — `DELETE
/api/v1/admin/accounts/{sub}/deleted?deletion=…`, with the value chino-api's answer
named, the admin's bearer and the token — within 10 seconds of its own, also where
the admin has gone before the answer: the person, who keeps their account, writes
again at once, and their data stays deleted. nothing is asked where chino-api named no
deletion, as one from before it named them answers. where the look cannot tell, it depends
on the deletion. one the identity provider took is most likely done, and nothing is
undone: an account that is there after all cannot write to chino-api for up to an hour, or
until an admin deletes it again. after one it did not take, the undo is asked, so that an
account that is there is not kept from writing; one that was deleted after all can then
write with a token still valid until it expires, and what it writes stays. a second try
for a person who is gone answers `404` and deletes the invites and notices the first one
left. chino-api's `409`
`deletion_not_kept` is nothing to undo; portal-api's log says what became of the look and
the undo. where the account stays and the undo fails, the person cannot write to
chino-api for up to an hour.

chino-api keeps the account's code through an admin's deletion, as the account may stay.
once the identity provider has deleted the account, portal-api has chino-api clear the
code — `DELETE /api/v1/admin/accounts/{sub}/lock`, with the admin's own bearer — beside
the request: the admin's answer neither waits for it nor fails with it. the account's id is
kept before the account is deleted (migration 024) and taken out once the code is cleared.
where chino-api does not clear it, or portal-api stops in between, the id stays open and is
tried again with the bearer of the next admin who opens or changes people; no bearer is
kept. the identity provider is asked before each call, and a code is cleared only where it
answers that it has no such user (`404` `User not found`) and a read of the realm's users
answers too; after any other answer the id stays open. an account it has is never named,
and its id is dropped ten minutes after the deletion began. a failure that may be one
account's alone holds up no other. a run over the open ids stops at one that would meet the
next account too (no answer, `401`, `403`, `429`, `502`, `503`, `504`): the next run is a
minute later at the earliest, and tries the account that failed last. a `404` of the lock
route is taken for a chino-api older than the account lock, which keeps no codes, only
where `GET /api/config` answers at the same address with chino-api's configuration, read
once in a run: then the id is dropped, else it stays open and the run stops. a person's
own deletion opens none: chino-api deletes their code with their data.

configuration: `PORTAL_PEOPLE_KEYCLOAK_URL` (in-cluster, e.g. `http://keycloak:80/auth`),
`PORTAL_PEOPLE_REALM`, `PORTAL_PEOPLE_CLIENT_ID`, `PORTAL_PEOPLE_CLIENT_SECRET`,
`PORTAL_PEOPLE_HIDDEN` (the platform's own accounts), `PORTAL_PEOPLE_MANAGE_URL` (external),
`PORTAL_USER_ROLE`, `PORTAL_PASSWORD_POLICY`, `PORTAL_INVITE_TTL`,
`PORTAL_ACCOUNT_DELETION_TOKEN`, `PORTAL_CHINO_API_URL`. the platform chart sets them with
bundled identity.

at `PORTAL_CHINO_API_URL` portal-api also reads chino-api's capability descriptor, without
a token, and `zae` then has chino-api's commands as `zae chino`: `accounts gone` and
`accounts gone delete`. without the address it offers none of them. `chino` is the
platform service's name: an addon whose descriptor calls itself so is not installed, and
one that is registered keeps its app and tiles while its commands are left out of what a
`zae` of this version is answered.

## notices

an addon can tell one person something — "your title is ready" — and every client that
person uses shows it: the bell in the portal's header, and the product apps through
chino-api (`GET /api/v1/notices`). the core does not know what a notice says: the text is
the addon's, plain text, and portal-api keeps it for its person (migration 015), shows it to
them and to nobody else, and forgets it.

| route | who | what |
|---|---|---|
| `POST /api/portal/notices` | an installed addon's service account | `{sub, title, body, link?, itemId?, open?}`: a notice for the person whose token subject is `sub`, from that addon — the token binds the addon, and a body that names one is refused |
| `POST /api/portal/me/notices` | a person | `{addon, title, body, link?, itemId?}`: a notice for themselves, from an installed addon they name — for an addon that holds no credential; it reaches nobody else, and names no page (`open` is refused) |
| `GET /api/portal/me/notices` | a person | `{notices, unread}`: their own, newest first, each with the addon's `addonTitle` and `addonIcon`, and `open` (`null` for none) — never whom it is for |
| `POST /api/portal/me/notices/{id}/read` | a person | one of theirs, read: `{unread}` |
| `POST /api/portal/me/notices/read-all` | a person | all of theirs, read: `{read, unread}` |
| `DELETE /api/portal/me/notices/{id}` | a person | one of theirs, deleted (`204`) |
| `GET /api/portal/notices?addon=` | admin | each addon's notices counted — `notices`, `unread`, `people`, `latest` — with `kept` and `retentionHours`; never what one says |

the rules hold whoever asks. a title is at most 80 characters and a body at most 280 (line
breaks allowed there), plain text without control or bidirectional formatting characters;
an item id is a short id (letters, digits and `. _ : -`, at most 128). the link is held to
the rule a slot row's link is — a path on this instance or an absolute http(s) URL on its
own origin, never `javascript:`, another host or `//host` — and a path is made absolute on
the instance's public origin when portal-api knows it. someone else's notice is `404`, as
one there is not. posting is limited per addon (100 at once, then one a second) and per
person posting to themselves (10, then one every six seconds): `429` with `Retry-After`. a
person keeps their newest 100, and every notice goes after `PORTAL_NOTICE_RETENTION`
(default `2160h`, 90 days), swept at boot and every hour. removing an addon removes its
notices; deleting a person removes theirs. every write is logged — who, and which notice —
and what a notice says never is.

a notice to oneself proves no addon sent it: whoever holds a person's bearer may name any
installed addon, and it reaches that person only. an addon that tells someone something
later — when their title is ready — posts with its service account (`zaentrum-addon`, the
client named after the addon), whose token binds the addon.

in place of a link, an addon's service account may name a page of its own the notice opens
in the apps (chino, chapter 19, section 19.5.6): `open`, `{"key": …, "with": {…}}`, the key
of a page for one thing — a `detail` contribution of the `extends.chino` its install
accepted — with every value that page takes, by name, each as text, as an app sends it:
`{"key": "title", "with": {"kind": "movie", "id": "4711"}}`. a key that names no page for
one thing of that addon, a value left out, one the page doesn't take or of another type or
not among its `values`, a value given as no text, one longer than 200 characters or with a
control character, more than 8 values, values longer than 1,000 characters together, a
value that would fill more than one segment of the page's path, and an `open` beside a
`link` are `400`, with the reason, and nothing is stored (migration 023 keeps the page with
the notice). each time the notices are served, the page is held again to the addon's
section as it is then — the addons read once, each section decoded once, for the whole
list: a notice whose page an upgrade removed, or that no longer takes its values, comes
back with `open: null`, and so does every notice's while the addons can't be read, which
the log says once; the notices are served all the same. the
page needn't be approved or on when the notice is posted: whether it is offered to the
person is the app's to look up when the notice is opened, in the list the routes for the
apps answer it, and one it no longer finds there only marks the notice read. a person
reads `open` with their notices, and chino-api passes it on to the apps.

## the pass

what an addon adds to the apps (chino, chapter 19) is read at the addon by portal-api, for
the person who asks. each such call carries a pass of portal-api's own as its bearer, in
place of the person's token, which never reaches the addon on those calls: nothing of the
person's request goes with it. a pass is a JWT signed with ES256 that names `iss` (the
platform's public origin, `PORTAL_PUBLIC_URL`, which the operator always gives, then
`/api/portal`; nothing of a request chooses it, and one that is given but is no address
signs no pass — only a portal-api run without it takes the origin each request came to, and
says so in its log once), `aud` (the addon's key), `sub` (the person's subject), `role` (`admin` for a
person who holds the platform's admin role, whichever app they signed in through, else
`user`), `iat` and `exp`, 60 seconds apart, the person's limits where they are known, and
nothing else. the app proxy is as it was: an addon's console and its commands still get the
person's token.

the limits are read from the verified token of the request, with no call to the sign-in
service:

| `limited` | `libraries`, `max_rating` | the person |
|---|---|---|
| `true` | one or both, as the person's own token has them: a list of library ids, a whole number | is limited to these; one left out is no limit of its kind, an empty `libraries` is no library |
| `false` | left out | has no limit |
| left out | left out | may have limits: they are not known |

- a claim the token leaves out is no limit only in a token that is made for the platform's
  audience (`OIDC_AUDIENCE`, `chino`) and carries `auth_time`, the time of the sign-in: the
  realm job maps that one last, after every limit, so a realm it has not finished doesn't
  read as "no limit". any other token leaves the limits not known, unless it carries both
  claims.
- a claim that is not what the realm puts there is the strictest value, as in chino-api: no
  library, the age 0.
- a picture's pass never says them: its address holds for a day, and is asked for without a
  sign-in.
- a changed limit is in the passes made with the person's next token. the bundled realm's
  tokens live 5 minutes, so it is there 5 minutes later at the most; another sign-in service
  sets its own time.
- an account with a limit is answered nothing of an addon (the apps, below), so its reads and
  actions reach none, and `limited` is `true` on none of today's routes.

| route | who | what |
|---|---|---|
| `GET /api/portal/pass/keys` | anyone | the JWK Set an addon checks a pass against: the key in use, and one replaced within the last ten minutes |

the key is an ECDSA key on P-256 in PEM at `PORTAL_PASS_KEY_FILE`: the operator makes it
once, in the Secret `zaentrum-portal-pass`, which the chart mounts into every replica. each
replica reads the file again every half minute and records the public half of the key it
signs with (migration 022), so every replica answers one set; a key replaced in the Secret
is taken up as the mounted file changes, and the one before stays in the set for ten
minutes. each key the registry holds is read again before it is served: only a public ES256
key on P-256 named by its own thumbprint, and only its public fields.
without the file portal-api signs no pass, and calls no addon for the apps.

## the apps

what the installed addons add to the apps people watch in (chino, chapter 19) is served to
a signed-in person on three routes, and an app never holds an addon's path: it names a
contribution and sends typed values. portal-api makes the declared read or action at the
addon, with a pass, and answers the template's fields.

| route | who | what |
|---|---|---|
| `GET /api/portal/contributions/chino?schema=1` | a person | their contributions, in the order an app shows them: `addon`, `addonTitle`, `key`, `slot`, `template`, `title`, `icon`; `schema`, `readAt`, `newer`. an `ETag`, and `304` to `If-None-Match` |
| `GET /api/portal/contributions/chino/{addon}/{key}` | a person | one's content: `words` for a group in search, `title` (a catalog id) for a section, and what `open.with` gave for a page for one thing |
| `POST /api/portal/contributions/chino/{addon}/{key}/actions/{action}` | a person | a declared action with the values of its `with`, typed, as the content gave them; answers `{"done": {"toast": …}}` |
| `GET /api/portal/contributions/chino/{addon}/pictures/{seal}` | anyone with the address | a picture the content named, fetched at the addon with a pass for whom the seal was made |

- **who is answered what.** a signed-in person, not a client's service account; nothing to
  an account with a rating cap (the `max_rating` claim, whatever its value) or limited to
  some libraries (the `libraries` claim, whatever its value). only what
  `model.Answerable` holds for, of an addon installed and switched on, and to admins alone
  what is for them (the admin role, whichever app). of all addons an app is answered two
  groups in search, three sections on a title's page and four pages, those of the addons
  installed first. without a key to sign a pass with, nothing. such an account is also not
  answered the slot rows an addon owns (`GET /api/portal/slots/{slot}`); rows of no addon
  stay.
- **values.** only what a contribution declares is called, with the values it declares,
  each held to its type (a whole number as it is written: `7`, never `+7` or `07`) and its
  `values`; a value that fills a segment of a path fills that one alone — one with `/` or
  `\`, a control character, or a dot segment (`.`, `..`, `..;x`) is `bad_value`, and the
  rest is escaped; an action, or a card's `open`, whose value from the answer doesn't fit
  is not offered; and the person's language: the first five ranges
  of the app's `Accept-Language`, each a language range with its weight, and nothing else
  of it, as the read's and the action's `Accept-Language`; a section's title is read at katalog-api
  (`PORTAL_KATALOG_API_URL`, `http://katalog-api`) with the person's own token, for its
  kind and its identities; a section that takes one the title lacks is answered empty.
- **the bounds.** a read 5 s, 3 s for a group in search; an action 10 s; an answer 256
  KiB; 60 reads and 10 actions a minute for one person at one addon. a read's answer is
  kept 10 s for the person, the role, the limits and the language, so two contributions with one read
  are one call; what is kept is 16 MiB at the most, the oldest dropped first, and an
  answer is dropped as it ends; a page's rows are read at once, and a row not read within
  5 s is left out; an action
  drops the person's kept reads of its addon.
- **the answer** is mapped as `show` says and passed on as plain text: control and
  bidirectional formatting characters as spaces, each value cut to its field's limit with
  "…", 20 cards, 50 rows of a list. nothing of the answer the template names no field for
  reaches the app. a picture is a path under the section's `pictures`; any other is left
  out. its address is sealed for 24 hours: the addon, the contribution, the path, whom it
  was made for and when it ends, encrypted under a key of its own derived from the pass key
  (AES-GCM; no token an addon could take for a pass). the picture is fetched while that
  contribution is still answered — approved and on — and passed on as it comes, a JPEG,
  PNG or WebP of 2 MiB at the most. one picture has one address for one person and one
  contribution within the hour (its end rounded down to the hour, its nonce an HMAC of what
  it seals), so a browser keeps it. 32 at once on a replica, 8 of one person's; one more
  waits for a slot, 128 of them for 3 s at the most, and only past that is `503`, with
  `Retry-After`. one address is fetched ten times a minute, one person's pictures 300.
- **refusals** carry a code and no sentence: `400 bad_value`, `404 no_such_contribution`,
  `409 addon_refused`, `429 too_many`, `502 addon_failed`, `504 addon_timeout`.

## mail

portal-api sends the platform's own mails, the test mail so far, through the SMTP server
an admin sets with the routes below. the settings are the platform resource's
`spec.mail`, which the operator gives portal-api as `PORTAL_MAIL_*`; a new
password goes alone into a new Secret, which portal-api writes and never reads. a link in
a mail and the platform's name in it come from the public address, `PORTAL_PUBLIC_URL`,
alone: without a full one, http or https and a host, no mail is sent, and with a user none
is sent while portal-api runs without its password. a mail is plain text in UTF-8 to one
address, over STARTTLS, TLS or none, the certificate checked; its headers are ASCII,
folded at 78 characters where they can be. portal-api signs in only with a user. an
address is one bare address of at most 254 characters, its domain a host name of at least
two parts, in ASCII letters. no setting takes a control character. its log says that a
mail of a kind was sent or refused, never an address and never the text.

| route | who | what |
|---|---|---|
| `GET /api/portal/mail` | admin | the settings without the password, `passwordSet`, `setUp`, `ready`, `secretMissing` (the condition `Mail` says the password's Secret is missing), `runByOperator` (false where the operator does not run the platform), `identity` (bundled or external), `alertMail`, and `recipients`: each admin's name and address, and the further addresses |
| `PUT /api/portal/mail` | admin | `{host, port, encryption, from, fromName, user, password, alertsTo}` into `spec.mail`, a password left out keeping the one kept (refused for another server, see below) and a port left out the encryption's default; checked first in a dry run, and written, with strict field validation (`fieldValidation=Strict`), so that a cluster that does not know `spec.mail` refuses it; answers `{generation}` |
| `PATCH /api/portal/mail` | admin | the fields of `PUT`, each optional: a field left out keeps what the resource holds, a port never set included; `port` `null` goes back to the encryption's own, an empty `user` or `fromName` and `alertsTo` `[]` empty them, and a password left out, `null` or empty keeps the one kept; the result is checked, refused and written as `PUT`'s |
| `DELETE /api/portal/mail` | admin | `spec.mail` removed; answers `{generation}` |
| `POST /api/portal/mail/test` | admin | `{to}`: the test mail, sent while the admin waits; answers `{to, message}` |

a refusal is `{"error": code, "values": {…}, "message": "…", "detail": "…"}`, as ADR-0023
part 4 has it: `error` names the case, and a code has one sentence; `values` are what its
sentence names, numbers and names as they are; `message` is the sentence a page shows until
the portal takes it from its message catalogue, and `detail` what the cluster said, for a
page's details and never its message. `values` and `detail` are there only where there is
something in them. a code the mail page words its own way starts with `mail_`; one worded
the same on every page is shared. `PATCH` refuses with whatever `PUT` refuses with.

the password kept goes to no other server than the one it was typed for: while one is
kept, a `PUT` or `PATCH` without a password is refused with `mail_password_needed` where the
server's name (case and a last dot aside), the port in use or the user would change, or the
encryption would become weaker (`tls`, then `starttls`, then `none`). a request whose
result has no user needs none.

the check holds for what is written over: `PUT` and `PATCH` read the request's body first and
the resource after it, write on the `resourceVersion` they read, with `secretName` beside the
server it belongs to, and where the cluster finds the resource changed they read it again and
check again, four times in all, before they refuse with `mail_resource_busy`. a `PATCH` with a
password takes the settings it does not name from what is there, so it is refused the same way,
at once, where a later try would write another server, port, user or encryption than the first.

from a terminal the routes are `zae portal mail`, `mail set` (which calls `PATCH`),
`mail test <address>` and `mail remove`: portal-api declares them in its capability
descriptor (`server/internal/api/mailcommands.go`).

a refusal of one of the server, the port, the encryption, the sender, the sender's name or
the further addresses names it in `values.field` (`host`, `port`, `encryption`, `from`,
`fromName`, `alertsTo`), of `PUT` and `PATCH`.

| code | status | route | the case |
|---|---|---|---|
| `mail_server_missing` | 400 | `PUT` | no server |
| `mail_server_invalid` | 400 | `PUT` | a server that is no host name or IP address, or not text |
| `mail_port_invalid` | 400 | `PUT` | a port that is no whole number from 1 to 65535: 0, a fraction, a number as text |
| `mail_encryption_invalid` | 400 | `PUT` | an encryption other than `starttls`, `tls` or `none` |
| `mail_sender_missing` | 400 | `PUT` | no sender |
| `mail_sender_invalid` | 400 | `PUT` | a sender that is not one address |
| `mail_sender_name_too_long` | 400 | `PUT` | a sender's name over 60 characters, or not text |
| `mail_further_address_invalid` | 400 | `PUT` | a further address that is no address, or `alertsTo` that is no list of text |
| `mail_further_address_limit` | 400 | `PUT` | more than 10 further addresses |
| `mail_user_needs_password` | 400 | `PUT` | a user, and no password typed or kept |
| `mail_password_needed` | 400 | `PUT` | a password kept, none given, and another server, port or user, or a weaker encryption |
| `mail_value_invalid` | 400 | `PUT` | a value of the wrong kind in a field with no code of its own, `user` or `password`, in `values.field` |
| `mail_control_character` | 400 | `PUT` | a control character in the server, the sender, the sender's name, the user, the password or a further address |
| `address_unsupported` | 400 | `PUT`, test | an address with accented or non-Latin letters: the sender, a further address, `to` |
| `mail_not_run_by_operator` | 409 | `PUT`, `DELETE` | the platform has no resource |
| `mail_settings_unknown` | 503 | `PUT` | the cluster does not know `spec.mail`, as under an operator from before mail settings: nothing is written and no Secret made |
| `platform_read_forbidden` | 503 | all four | the cluster does not let portal-api read the resource |
| `mail_resource_busy` | 409 | `PUT` | the platform's settings changed under every try, or so that a password given would go elsewhere; nothing is written |
| `mail_write_forbidden` | 503 | `PUT`, `DELETE` | the cluster does not let portal-api change it |
| `mail_write_refused` | 422 | `PUT`, `DELETE` | the cluster refuses the settings, a field of `spec.mail` its schema does not know among them |
| `cluster_unexpected_answer` | 502 | all four | any other answer of the cluster |
| `address_invalid` | 400 | test | `to` is no address |
| `address_placeholder` | 400 | `PUT`, test | the sender, a further address or `to` is a placeholder, at `zaentrum.local` |
| `mail_not_set_up` | 409 | test | mail is not set up |
| `mail_not_ready` | 409 | test | set up, and not ready yet: the settings are being applied, or portal-api has no full public address |
| `mail_password_missing` | 409 | test | the operator says the password's Secret is missing, or portal-api runs with a user and no password |
| `mail_server_unreachable` | 502 | test | no connection to the mail server, or it broke |
| `mail_encryption_not_offered` | 502 | test | the server does not offer the encryption chosen |
| `mail_certificate_unverified` | 502 | test | the server's certificate did not pass the check |
| `mail_sign_in_refused` | 502 | test | the server refused the user or the password |
| `mail_sender_refused` | 502 | test | the server refused the sender's address |
| `mail_recipient_refused` | 502 | test | the server refused the address, in `values.address` |
| `mail_server_timeout` | 502 | test | the server did not answer in time |
| `mail_server_answered` | 502 | test | the server refused the mail in its own words, in `values.words`, without the password it may have quoted, as it is or in base64; where the sign-in failed, or the password is shorter than 8 characters, `values.words` is the reply's code alone |

the five with the cluster in them carry `detail`. "test" is `POST /api/portal/mail/test`. a
field of the wrong kind is refused with its field's code, never in the decoder's words; a
body that is no JSON object, or holds a field the route does not take, gets the shared
answer, `invalid json: …`, as on every route.

configuration: `PORTAL_MAIL_HOST`, `PORTAL_MAIL_PORT`, `PORTAL_MAIL_ENCRYPTION`,
`PORTAL_MAIL_FROM`, `PORTAL_MAIL_FROM_NAME`, `PORTAL_MAIL_ALERTS_TO` (comma-separated),
`PORTAL_MAIL_USERNAME`, `PORTAL_MAIL_PASSWORD`, `PORTAL_MAIL_SECRET` (the name of the
password's Secret) and `PORTAL_PUBLIC_URL`. the operator sets them from `spec.mail`.

## what is kept of automations

- a run goes with its log 90 days after it ended, or as many as `PORTAL_AUTOMATIONS_RUNS_KEPT_DAYS` says (7 to 365; the operator sets it from `spec.automations.runsKeptDays`); one that ran to its end stays while an older failed one does.
- a long text of a log, as what a step was given, a request or an answer, is whole until the run ended, 7 days more where it failed, and is then cut to 64 KiB.
- a notice of what an automation told is kept 90 days after it was last told, which nothing sets otherwise.
- a restore that brings the data alone into a database that already has its numbers is not seen, and brings the pauses of its own time with it: switch automations off before it (`spec.automations.enabled`), and delete the row of `automation_home` after it, before they are switched on again.
- while the server's number can't be read, a restore into another server that gives the same numbers is not seen.

## alerts

portal-api reads the status of the platform's resource every 60 seconds, as itself, and
starts and ends the platform's five alerts: a part is not ready, a volume is almost full,
the certificate ends soon, no good backup, an update failed. one alert of a kind is active
for one subject; where portal-api runs more than once, one checks at a time, under an
advisory lock, reading the status once it holds it, and the table's unique index on the
active ones keeps it to one alert. a check's transaction waits at most 10 seconds for a
lock and stands idle at most 60, and where no check has run for 5 minutes the log says
so once. a check writes every start and every end before any mail goes, and the mails go
on a loop of their own. an alert is kept 90 days after it ended, swept every hour. a resource younger
than an hour raises none, and a platform the operator does not run has no status to read.
the thresholds are `spec.alerts`, with their defaults where it names none; whether the
operator says since when a part is not ready is learned from a dry run of a write of
`spec.alerts`, validated strictly.

an alert is mailed when it starts, once to every admin whose account is enabled and has an
address and to every further address of `spec.mail.alertsTo` that is no placeholder, each
address once — the people the mail page lists under alerts go to — and when it ends to
the addresses the start reached. not while mail is not set up, alert mail is off or nobody
has an address, nor when a start of the same alert was mailed in the last 24 hours, as the
check that writes the start finds it: then never, its end neither. a mail the server does not take, or one held back while
mail is not ready, is tried again after 5 minutes, three times in all; each try is claimed
under a lock of the alert's row, so an address gets each mail once; a start that is being
sent as the alert ends is written when it is over, and gets its end mail where it went.
once the end mail is done the addresses go, from the server's own words too.

an admin finds the alerts in the bell, above the notices: the active ones and those that
ended within 7 days, each opening the page that explains it. the alerts page
(`/portal/alerts`) shows what is watched, with its thresholds, and the alerts of the last
90 days.

| route | who | what |
|---|---|---|
| `GET /api/portal/alerts` | admin | `{available, alerts, more, unseen, watched}`: every active alert and the newest 500 that ended in the last 90 days, each `{id, kind, about, title, text, values, link, startedAt, endedAt, state, mail, seen}`, `state` `active` or `ended`; `watched`, the five with their `setting` (`value`, `least`, `most`), it as a sentence in `when`, and what the status says `now` (`state`, `values`, `message`); `{available: false, reason: "no-operator"}` alone where the operator does not run the platform; where the cluster cannot be read, the alerts kept, and each of `watched` with `now.state` `status-unreadable` |
| `PATCH /api/portal/alerts/settings` | admin | any of `{partNotReadyMinutes, volumeFullPercent, certificateDays, backupAgeDays, mail}` into `spec.alerts`, with strict field validation; answers `{generation}` |
| `POST /api/portal/alerts/{id}/read` | admin | the alert, seen by the admin who asks; answers `{unseen}` |
| `POST /api/portal/alerts/read-all` | admin | every alert, seen by the admin who asks; answers `{read, unseen}` |

`mail` of an alert is `{state, addresses, sent, reason, message}`, `state` one of `sent`,
`sending`, `not-set-up`, `off`, `no-address`, `admins-unread`, `sent-recently`,
`ended-before-mail` and `failed`, with `failed` the reason as a refusal.

from a terminal these are `zae portal alerts`, `alerts set` (`--part-not-ready-minutes`,
`--volume-full-percent`, `--certificate-days`, `--backup-age-days` and `--mail`, which asks
first), `alerts read <id>` and `alerts read-all`, declared in
`server/internal/api/alertcommands.go`.

| code | status | route | the case |
|---|---|---|---|
| `alerts_threshold_invalid` | 400 | `PATCH` | a threshold that is no whole number in its range, in `values.field`, `.least` and `.most` |
| `alerts_value_invalid` | 400 | `PATCH` | `mail` that is not true or false |
| `alerts_not_run_by_operator` | 409 | `PATCH` | the platform has no resource |
| `alerts_settings_unknown` | 503 | `PATCH` | the cluster does not know `spec.alerts`, as under an operator from before them: nothing is written |
| `alerts_write_forbidden` | 503 | `PATCH` | the cluster does not let portal-api change the resource |
| `alerts_write_refused` | 422 | `PATCH` | the cluster refuses the settings |
| `platform_read_forbidden`, `cluster_unexpected_answer` | 503, 502 | `GET`, `PATCH` | as on the mail routes |

## backups

the operator backs up the platform's databases, lists the sets on the backups' claim and
restores one; portal-api reads where that stands in the status of the platform's resource,
and asks for it with the annotations the operator answers. it makes, reads and restores no
backup itself.

a restore replaces every database, so it takes the platform's name, `spec.hostname`, as
typed and compares it to the letter. what is refused is decided on one reading of the
resource, and the annotations are written only while the resource is still as it was read:
of two admins who ask at once, one gets the refusal. the log says who asked for what, and
what was refused.

to restore a backup of another install, first put that install's Secrets in place, or the
operator's jobs cannot sign in to the identity provider afterwards.

| route | who | what |
|---|---|---|
| `GET /api/portal/backups` | admin | `{available, platform, version, enabled, noVolume, schedule, retention, claim, state, last, failure, backups, restore, restoreAsked, request, timeZone, nextRun, timeZoneRefused, runningSchedule, scheduleText, waitingScheduleText}`; `schedule` the one `spec.backup` asks for, `runningSchedule` the one the backups' job holds, as `status.backup.schedule` names it (`""` where it names none and while backups are off), which differs while the operator does not apply the one asked for, and `waitingScheduleText` the one asked for while another runs, with its own zone alone, else `""`; `timeZone` the zone the backups' job reads the schedule in, `nextRun` when it is next due there and `timeZoneRefused` why `spec.backup.timeZone` is not used, as `status.backup` has them (`""`, `null` and `""` where it says none; no next run and no refusal while backups are off); `scheduleText` the schedule that runs, else the one asked for, as it is said: with the zone it is read in (its own where it names one with `TZ=` or `CRON_TZ=`, else the reported one) or `the cluster's time`, and an interval (`@every`) alone; `noVolume` where no backup is made because the databases are not on a volume of their own, which `enabled` and `state` answer as they do for backups switched off; `restoreAsked` the value of a restore asked for that the operator has not taken up, `""` for none; `state` one of `running`, `off`, `failed`, `none-yet`, `old` (none newer than `spec.alerts.backupAgeDays` days) and `ok`, the first that holds; `failure.reason` only while the last backup is the one that failed; `restore` as `status.backup.restore` has it, with `reason`, the condition `Restore`'s, where it was refused; after a change of the claim no set is listed until the operator has read the new one; `{available: false, reason}` alone, `no-operator` or `external-databases`, where there is nothing to say |
| `PATCH /api/portal/backups` | admin | any of `{enabled, schedule, retention, claimName}` into `spec.backup`, with strict field validation, an empty schedule or claim the operator's own; `claimName` not while a restore waits or runs; answers the four as they are then |
| `POST /api/portal/backups` | admin | a backup now (`zaentrum.io/backup-request`); 202 `{request}`, answered once `request` of `GET` is that value |
| `POST /api/portal/backups/look` | admin | the claims are read again (`zaentrum.io/storage-request`); 202 `{request}`, answered once `claim.request` is that value |
| `POST /api/portal/backups/{name}/restore` | admin | `{confirm, anyVersion, lastRestore}`: the restore of that set (`zaentrum.io/restore-request`), with `anyVersion` true also of one whose version cannot be compared (`zaentrum.io/restore-any-version`, removed otherwise); `lastRestore`, which may be left out, is the `restore.request` the caller knows of, `""` for none: nothing is set where the status has another by then; 202 `{request}`, which `restore.request` is once the operator has taken it |

from a terminal these are `zae portal backups`, `backups look`, `backups now` and
`backups set` (`--enabled`, `--schedule`, `--keep`, `--claim`, which asks first): portal-api
declares them in its capability descriptor (`server/internal/api/backupcommands.go`). with
`--wait`, `look` waits two minutes at most for the reading and `now` for the backup's end,
exit 1 where it failed; both then print what `backups` prints. a restore is `zae`'s own
command and is not declared.

| code | status | route | the case |
|---|---|---|---|
| `backups_schedule_invalid` | 400 | `PATCH` | a schedule the cluster would not take: neither five cron fields nor one of its words, such as `@daily`; `values.field` is `schedule` |
| `backups_retention_invalid` | 400 | `PATCH` | no whole number from 1 to 365; `values.field` is `retention` |
| `backups_claim_invalid` | 400 | `PATCH` | a name no claim can have; whether there is one of that name is not checked; `values.field` is `claimName` |
| `backups_value_invalid` | 400 | `PATCH`, restore | `enabled` or `anyVersion` that is not true or false, or `lastRestore` that is no text, in `values.field` |
| `backups_off`, `backups_no_volume` | 409 | `POST` | backups are off; the databases are not on a volume of their own |
| `backups_running`, `backups_waiting` | 409 | `POST` | a backup runs; one asked for has no answer yet |
| `restore_name_mismatch` | 400 | restore | `confirm` is not the platform's name |
| `restore_running`, `restore_waiting` | 409 | restore, `POST`, `PATCH` with `claimName` | a restore runs; one asked for has no answer yet |
| `restore_since` | 409 | restore | another restore has ended since the one `lastRestore` names |
| `restore_backup_not_found` | 404 | restore | the claim does not hold the set |
| `restore_backup_incomplete` | 409 | restore | the set has no checksums |
| `restore_version_newer` | 409 | restore | a newer release made the set: never restored; `values.version` and `.platform` |
| `restore_version_not_comparable` | 409 | restore | its version cannot be compared, and `anyVersion` is not true; `values` as above |
| `backups_not_run_by_operator`, `backups_databases_external` | 409 | all but `GET` | the platform has no resource; its databases are external |
| `backups_resource_busy` | 409 | the three `POST`, `PATCH` with `claimName` | the resource changed on every one of four attempts |
| `backups_settings_unknown` | 503 | `PATCH` | the cluster does not know `spec.backup` |
| `backups_write_forbidden`, `backups_write_refused` | 503, 422 | all but `GET` | the cluster does not let portal-api change the resource; it refuses the change |
| `platform_read_forbidden`, `cluster_unexpected_answer` | 503, 502 | all five | as on the mail routes |

## storage

the storage page (`/portal/storage`) shows the volumes as the operator measured them
(`status.storage`), what the library takes as katalog-manager adds it up (`libraryStorage`,
asked with the admin's own sign-in, within 20 seconds), the databases and the largest
titles. volumes that share a filesystem are one disk, whose size and free space are said
once. the catalog is asked one question at a time, and its answer is given again for a
minute, to whoever is an admin; a failure for ten seconds.

| route | who | what |
|---|---|---|
| `GET /api/portal/storage` | admin | `{available, volumes, databases, request, measuringError, volumeFullPercent, library, largest, otherBytes, libraryError}`; `available` false with `reason` `no-operator` where the operator does not run the platform; `library` with `unsized`, the files without their size, and `otherBytes` what else is on the library's disk, never below 0; `limit` (50, 200 at most) and `offset` for the titles, an offset above 0 asking for the titles alone, refused `storage_catalog_unanswered` (502) where the catalog does not answer; `library=no` leaves the catalog unasked |
| `POST /api/portal/storage/measure` | admin | every volume measured now (`zaentrum.io/storage-request`); 202 `{request}`, answered once `request` of `GET` is that value |

from a terminal these are `zae portal storage` (the 10 largest titles; `--limit`, `--all`)
and `zae portal storage measure` (`--wait` waits two minutes at most, and prints what
`zae portal storage` prints), declared in
`server/internal/api/storagecommands.go`. a refusal is `storage_not_run_by_operator` (409),
`storage_write_forbidden` (503), or `platform_read_forbidden` and
`cluster_unexpected_answer` as above.

## develop

```bash
npm install          # builds the vendored @nalet/design-system tarball
npm run dev          # vite dev server
npm run build        # production bundle into dist/
```

## build the container

```bash
docker build -t zaentrum-portal .
docker run -p 8080:8080 zaentrum-portal      # http://localhost:8080 -> /portal/
```

the image is a static nginx serving the built SPA on port 8080 (non-root). configure the
OIDC issuer through your platform's `/api/config` endpoint.

## deploy

deployment manifests and the GitOps wiring for the reference instance live separately
(GitLab, deploy-only). this repository is the application source.

## license

[MPL-2.0](LICENSE).
