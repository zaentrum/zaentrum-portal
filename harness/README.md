# UI harness

Renders a portal view in a real browser with **no cluster, no Keycloak and no
portal-api** — against data shaped like the live environment.

It exists because the portal has no other way to be verified: every view sits
behind OIDC and a namespace-scoped API, so the only previous way to look at a
change was to deploy it. When the registry credential died (2026-08-05) that
became impossible for 36 hours, and several UI changes piled up unseen.

    node harness/mock-server.mjs &           # fake portal-api on :8791
    npx vite --config harness/vite.config.ts # the real component on :8792

    http://localhost:8792/                   # operator console
    http://localhost:8792/?view=settings     # app registry console
    http://localhost:8792/?view=launchpad    # launchpad, with the setup checklist
    http://localhost:8792/?view=people       # the People page
    http://localhost:8792/?view=shell        # the launchpad in the shell: the top bar, the notices bell, the user menu
    http://localhost:8792/?view=app          # the app as built, with its own routes and sign-in screens
    http://localhost:8792/?view=invite&token=<token>  # the invite page a link opens

Ports taken? `MOCK_PORT` moves the mock, and the dev proxy with it;
`HARNESS_PORT` moves the page:

    MOCK_PORT=8795 node harness/mock-server.mjs &
    MOCK_PORT=8795 HARNESS_PORT=8796 npx vite --config harness/vite.config.ts

`oidc-stub.tsx` stands in for `react-oidc-context` via a Vite alias, so
`usePortalApi` still runs its real fetch path — only the token is fabricated.
Signing in again says so in the browser's console and comes back to the
address the page asked to return to, as a sign-in that succeeds does; with
`?signin=unreachable` it fails as the library's does where the sign-in service
can't be reached, until `window.harnessSignIn` is set to `'reachable'`; with
`?signin=away` the sign-in page is never answered, and the promise resolves on
`pageshow`, as after the browser's Back. `window.harnessSignInAs('…')` signs in
another user without the page loading anew. `?session=none` plays a page that
holds no sign-in and `?session=expired` one whose access token has run out;
either way a renewal that is asked for fails, until `window.harnessSilent` is
set to `'renews'`.
`federation-stub.ts` stands in for the federation plugin in `?view=app`.
The component, its CSS and the design system are all the real ones.

Two bugs were caught here that reading the code did not surface: a per-row
group badge repeated on all 14 platform rows (redundant with the section
heading it sat under, and it made the service column ragged), and three
independently auto-sized tables whose columns did not line up.

`mock-server.mjs` answers as a running platform does — 14 platform services,
some of them in ImagePullBackOff — plus one installed
addon, `example`, made of three containers (one crash-looping, one not
deployed), addon workloads no installed addon declares, and one deliberately
unclaimed workload, so every section of the operator console renders. The
settings console's addons tab reads the same fixture: a refresh-available
badge, the containers column, and a setup checklist whose status the browser
fetches through the app proxy (one summary carries markup on purpose, to show
it renders as text). `example` adds to the apps a group in search, a section
on a title's page, a page and a page for one thing: **check** lists them,
**refresh** leaves the section waiting for approval, and installing from the
check's dialog approves it. Its row says **waits for your approval** while one of them waits, and,
expanded, lists them with their switches:
the section waits for approval, with **approve** beside it, and the page for
the admins is switched off. A switch and **approve** change them; with the
cookie `mock-contributions=changed`, **approve** is refused as an approval of
a list whose addon was refreshed since.

Chart addons are served by an in-memory stand-in for the operator: settings →
addons → **add from a chart** walks the whole wizard. Any chart reference plans
(e.g. `oci://registry.example.org/charts/notes` with version `1.2.0`, or
`https://charts.example.org/notes-1.2.0.tgz`); the plan is generated from the
chart's name and carries a values schema with a secret input, a generated one,
an enum, a checkbox, a nested group and a JSON field. Until the database
password is set the plan has a values error — paste it among the values
(`{"config":{"password":"…"}}`) and the plan offers to move it to the secret
inputs; a reference containing
`privileged` plans with a violation, so a refusal renders. A plan turns current
about a second after each change, an install brings its two workloads up one
after the other, and the addon reads as registered a second after it is ready.
`sample` is seeded installed and registered from chart 1.0.0, for the row
actions: upgrade (plan, changes, apply or cancel), values, remove with "keep
values". An address that collides with an addon added by address (`example`) is
refused like the server refuses it.

    http://localhost:8792/?view=settings               # chart addons available
    http://localhost:8792/?view=settings&charts=off    # an older portal-api: no "+"
    http://localhost:8792/?view=settings&charts=nocrd  # a cluster without the resource type

The operator console's controller card renders from `status.controller`, and
every install source sends the reader somewhere different, so each one can be
looked at — including the operator that reports nothing, which is every
operator older than the field:

    http://localhost:8792/?controller=olm        # a subscription, with a VERSION on the channel
    http://localhost:8792/?controller=manifest   # digest-pinned, applied from the install manifest
    http://localhost:8792/?controller=appliance  # the appliance carries it
    http://localhost:8792/?controller=unknown    # installed somehow; all three paths named
    http://localhost:8792/?controller=moving     # pinned to a commit, following a moving channel tag
    http://localhost:8792/?controller=none       # an older operator: nothing reported

`moving` is the live shape on the demo: `availableUpdate` is a channel tag
(`latest`), not a version, so the badge says the channel serves a different
image instead of offering "latest" as if it were a release.

Nothing in that card is a control, whichever mode is on: the controller is
updated outside the platform, and a button here could only look like it worked.

The verification card renders from `operator.verification`, served by a
stand-in for the operator verifying the platform. Each mode is a record the
console starts from, and **verify now** plays the whole round trip in any of
them: the request waits about a second and a half for the operator, the run
takes four, and the toolbar says how it ended. A request made while a run is
in progress waits for it, and one made while another waits joins it, as the
server does:

    http://localhost:8792/                          # failed after the last update (the degraded estate)
    http://localhost:8792/?verification=passed      # passed, one warning
    http://localhost:8792/?verification=running     # a run in progress; it ends a few seconds later
    http://localhost:8792/?verification=requested   # a request waiting for the operator
    http://localhost:8792/?verification=never       # no run reported, as every older operator
    http://localhost:8792/?verification=off         # switched off: no button, and the last record
    http://localhost:8792/?verification=unreadable  # a record portal-api could not read
    http://localhost:8792/?verification=old         # a portal-api older than the field: no card

Every change the operator console makes asks first, and the mock answers it
the way portal-api does: **update to** sends the version shown (one the
operator replaced is refused 409), the admin stack — portal-api, the portal,
the catalog manager — keeps one replica (its step to 0 is disabled), and a
restart of a workload that recreates its pods (analyzer, katalog-ingest,
transcoder) says it goes down until the new pod is ready. In settings, a core
entry (chino, the apps and manage spaces) has no delete, every other delete
says what goes with it, tiles and spaces carry who sees them (the ops space is
for the ops role only), and a chart addon's **values** are planned first: the
dialog shows the plan and asks, and cancelling puts the values back.

The launchpad view shows the first-run setup checklist an admin sees until
setup is marked done. The mock stands in for portal-api's setup endpoints
and for what they read — the catalog manager and the operator — and plays
every action: a key saved is set (one that is the v3 API key is refused
before it is sent), **scan now** runs four seconds and finds 14 files, the
pipeline switched on (it asks first) brings its workers up within three —
the transcoder stays Unschedulable, as on a box with no GPU node — and
**done** asks while steps are open. Settings then says who marked it done,
and **show setup again** reopens it:

    http://localhost:8792/?view=launchpad                     # a fresh appliance
    http://localhost:8792/?view=launchpad&setup=scanning      # a scan under way
    http://localhost:8792/?view=launchpad&setup=ready&gpu=1   # every step done
    http://localhost:8792/?view=launchpad&setup=unknown       # a catalog manager that does not answer
    http://localhost:8792/?view=launchpad&setup=old           # a portal-api without setup: no card
    http://localhost:8792/?view=settings&setup=done           # marked done: show setup again

`setup=filled` has a key and a library, `setup=https` a public host over
https; `gpu=1` gives the cluster a GPU node, so the transcoder runs.

The backups page (`?view=shell&at=/backups`) reads six backups as portal-api
answers them, one of another platform, one of a newer version, one whose
version isn't known and one incomplete. A backup asked for is made, and
settings are written, after a moment; a restore asked for, confirmed with the
platform's name `media.example.org`, is followed by nothing answering for a
while and then has ended. `backups=` picks another state: `none` (no backup
yet), `failed`, `old`, `disk` (backups and databases on one disk), `off`,
`no-volume` (the databases are not on a volume of their own), `running`,
`restore-asked` (a restore nothing has taken up), `restore-failed`,
`restore-refused`, `external`, `unmanaged` and `forbidden`, and, for a
schedule with a time zone, `zone`, `zone-none` (no backup yet), `zone-refused`,
`zone-waits` (another schedule runs than the one asked for), `zone-own` (the schedule
names its zone itself) and `every` (an interval):

    http://localhost:8792/?view=shell&at=/backups&backups=failed

The people console reads seven people as portal-api answers them: you (Anna, an
admin), the first admin — Keycloak's, so nothing of it changes here — another
admin, a child with every limit set and an open invite, one capped at 6 who
joined, one whose link expired and one switched off whose link was revoked. A
row opens the person's page, with the tabs account, rights and security. A save
asks nothing; new invite link, switch off and delete ask first; each plays out
as the server answers it, refusals included, and a link is shown once. The mock
logs the token of the seeded open invite at start; `?view=invite&token=…` opens
it, and a link made in the console works there too — once:

    http://localhost:8792/?view=people&people=external     # people in an identity provider
    http://localhost:8792/?view=people&people=unavailable  # no secret for the people client
    http://localhost:8792/?view=people&libraries=one       # a catalog with one library
    http://localhost:8792/?view=people&libraries=empty     # a catalog with none yet
    http://localhost:8792/?view=people&libraries=more      # a catalog with a fourth library
    http://localhost:8792/?view=people&libraries=none      # a catalog that did not say
    http://localhost:8792/?view=shell&at=/people/p-4       # Mia's page
    http://localhost:8792/?view=shell&at=/people&change=stops  # a promotion stops part way
    http://localhost:8792/?view=shell&at=/people&limits=all    # every limit offered
    http://localhost:8792/?view=shell&at=/people&limits=age    # the rating cap alone

The security tab says whether a code, a second factor and a password are set: Mia
has all three, the first admin too, Anna a second factor of her own, Leo a passkey,
the others neither code nor second factor, and Opa Hans no password. `security=` picks what it meets:

    http://localhost:8792/?view=shell&at=/people&security=nolock  # chino-api did not say whether a code is set
    http://localhost:8792/?view=shell&at=/people&security=stays   # the identity provider keeps a second factor
    http://localhost:8792/?view=shell&at=/people&security=down    # one person can't be read

The console offers only the limits named nowhere in `NOT_HELD_YET`
(src/lib/people.ts). The harness can show either side of that list.

`mail=` (below) also picks what becomes of an invite's mail: not set up without
it; with `ready` the console offers **send the link by mail** and the mail is
sent, with `sendfail` the server refuses it:

    http://localhost:8792/?view=shell&at=/people&mail=ready
    http://localhost:8792/?view=shell&at=/people&mail=sendfail

The mail page is inside the shell, at `at=/mail`. `mail=` picks where mail
stands: not set up without it, `ready`, `applying`, `missing` (the password's
Secret), `external` and `external-off` (an external identity provider),
`unmanaged` (no operator), `nobody` (no admin has an address), `unread` (the
admins can't be read), `testfail` (the server refuses the test mail), and
`forbidden` and `down` (the page couldn't load). A write is answered and
changes nothing:

    http://localhost:8792/?view=shell&at=/mail              # not set up
    http://localhost:8792/?view=shell&at=/mail&mail=ready   # set up and ready
    http://localhost:8792/?view=shell&at=/mail&mail=testfail

The storage page is at `at=/storage`. Without `storage=` it answers two disks,
the library, the databases and 61 titles; `storage=` picks another state:
`partial` (files without their size), `full`, `failed` (the last measuring),
`unmeasured`, `nocatalog`, `empty`, `external` (databases), `unmanaged` (no
operator), `down`, `refused` and `slow` (a measuring). The routes are in
`mock-storage.mjs`:

    http://localhost:8792/?view=shell&at=/storage
    http://localhost:8792/?view=shell&at=/storage&storage=partial

The alerts page is at `at=/alerts`, and an admin's bell shows the same alerts on
every page. Without `alerts=` nothing is wrong; `alerts=` picks another state:
`some` (two active, three that ended), `ended`, `unread` (the platform's status
can't be read), `older` (an older operator), `unmanaged` (no operator),
`refused` (the settings are not saved), `down`, and `old` (a portal-api without
alerts). The routes are in `mock-alerts.mjs`:

    http://localhost:8792/?view=shell&at=/alerts&alerts=some

The automations' pages are at `at=/automations`, one automation at
`at=/automations/<full name>`. `mock-automations.mjs` answers them from the
answers in `server/internal/api/testdata/automations/`; `automations=` picks
what stands (`loaded`, `paused`, `copied`, `removed`, `none`, `down`, `old`,
`slow`), and `automations-on=1` says that automations run:

    http://localhost:8792/?view=shell&at=/automations                  # off
    http://localhost:8792/?view=shell&at=/automations&automations-on=1&automations=paused

`automations=ask` holds runs that ask the admins, wait for a fact or were started by one
(`mock-questions.mjs`; `questions=<n>` adds n open questions to the bell, `answer=taken` has
another admin answer first). The editor's palette offers two facts then, and with `facts=1`
in any mode; `away=<fact>` names one nobody sends.
`told=some` puts what automations told into an admin's bell (`old`, `down`);
`switch=unrun`, `forbidden`, `refused` or `cluster` refuses the automations'
switch; `automations=restored` holds two automations a restore paused, which the
backups page at `at=/backups` shows.

`inner=1`, beside any mode, has automations a step may run (`own.back` closes a
circle, `own.deep` is a chain the server calls over five deep) and runs inside
others or begun by a failure (`mock-inner.mjs`):
`at=/automations/own.whole/runs/00000000000000000000000000000101` waits for one
inside it, `…104` was begun by a failure, `…108` and `…109` name runs that are
gone, `…110` has the step with a run inside below 60 newer rows, `…111` is
stopped while the run inside it still goes on for two reads, `…113` has one in a
loop of two rounds and `…114` one for each of two tries.

`again=1`, beside any mode, has failed runs that are run again from a step
(`mock-again.mjs`), at `at=/automations/own.night/runs/<id>`: `…201` failed at a
call without an answer, `…202` was refused, `…203` has a cleared log of a run
inside, missing values and a run beside it, `…204` forty calls of one step,
`…205` is past its seven days, `…206` was run again (by `…301`), `…207` to
`…209` are of an automation that is paused, removed or not approved, `…210` is
done, `…211` failed outside its steps, `…212` is of the version that runs now,
`…213` is inside another run, `…214` goes on inside a frame and `…216` inside
one with more places than are named. `again=old`,
`forbidden`, `changed` or `not-told` changes one thing, as the file says.

`test=1`, beside any mode, has two automations that can be tested
(`mock-test.mjs`): `own.flow` in the editor, with a step of each kind a test
treats differently, and `zaentrum.tidy` on its page. A test goes through the
flow as the server does. `test=old`, `none`, `runs`, `slow`, `held`, `moved` or
a refusal's name changes one thing, as the file says; `starts=1` gives them a
start of every kind.

`automations=runs` holds the automations whose runs the server's answer files
show. A run is at `at=/automations/<full name>/runs/<id>`, the ids the files
hold (`00000000000000000000000000000001` done, `…02` running, `…03` to `…05`
waiting, `…06` paused, which **stop** stops, `…07` and `…08` failed, `…09` with
a text that was cut, `…10` with texts the list of steps only begins, `…11` with a
plan that failed, `…12` gone on past a failed step, `…13` by a schedule, `…14`
stopped as withdrawn; `…15` stands in own.done's list and shows `…01`'s steps):

    http://localhost:8792/?view=shell&at=/automations/own.done&automations-on=1&automations=runs

`automations=drawing` holds the runs whose drawing the answer files hold, each
with its flow (`drawing=1`) and its marks: `…01` without a step yet, `…02`
failed, `…03` going on, `…04` waiting, `…05` done, `…06` with a flow that can't
be read:

    http://localhost:8792/?view=shell&at=/automations/own.round/runs/00000000000000000000000000000002&automations-on=1&automations=drawing

`automations=frames` holds the runs with loops and branches, at the same
addresses: `…01` three items at once, `…02` stopped at a failed item, `…03`
gone on past one, `…04` a loop in a loop, `…05` side by side, `…06` all
waiting, `…07` 10,000 items. An `item=<frame>:<n>` is answered with that item's
marks.

The editor is at `at=/automations/<full name>/edit`; any other automation's
flow is read there. The mock holds each draft with its revision, as the server
does, and lists a saved draft's problems with the front end's own check. The
cookie `mock-who=` names who saves, so two browsers play two admins.
`automations=publish-first` holds a draft that was never published,
`publish-next` a published automation with a draft that changes a step, and
`versions` the same with both published; publishing makes the draft the newest
version.
`palette=unanswered` leaves a service out as one that did not answer, and
`palette=leftout` names commands the palette leaves out:

    http://localhost:8792/?view=shell&at=/automations/own.sweep/edit&automations-on=1

The shell view keeps its routes in memory: `window.harnessGo(-1)` and
`harnessGo(1)` in the browser's console go back and forward.

The shell view is the launchpad inside the shell, under the design system's top
bar: the product's name, the notices bell and the user menu behind the
person's avatar. It takes the whole window, as the shell does. The person
signed in is Anna Urban, an admin, so the menu offers settings and a
couldn't-load page the link to the logs; `me=viewer`
signs in someone who is not, and `name=`, `email=` and `username=` replace a
claim of the sign-in (an empty one plays an account without it). `at=` opens
the shell at a route: the launchpad, or the settings, operator, People and
backups consoles, whose name the bar then shows beside the product's:

    http://localhost:8792/?view=shell&me=viewer        # not an admin: sign out alone, no settings
    http://localhost:8792/?view=shell&at=/operator     # a console inside the shell
    http://localhost:8792/?view=shell&name=&email=     # an account with a username only

The launchpad shows one space at a time, with the spaces bar under the top
bar. The admin has three: apps, manage, and settings, which the mock answers
last with the consoles, as portal-api does since H.C4; `settings=old`
plays a portal-api from before, which answers no settings, so the page draws it
itself. The viewer has apps alone, and so no bar; `me=ops` signs in someone of
the ops role, who has two, apps and ops. `at=` opens a space at its address,
and one the person does not have opens the first:

    http://localhost:8792/?view=shell&at=/spaces/manage          # the manage space
    http://localhost:8792/?view=shell&at=/spaces/settings        # the settings space
    http://localhost:8792/?view=shell&at=/spaces/settings&settings=old  # the same, drawn by the page
    http://localhost:8792/?view=shell&me=ops&at=/spaces/ops      # two spaces, the second one
    http://localhost:8792/?view=shell&me=elsewhere               # the admin role through another client
    http://localhost:8792/?view=shell&me=viewer                  # one space: no bar
    http://localhost:8792/?view=shell&at=/spaces/nowhere         # no such space: the first one

The harness keeps its routes in memory, so the address bar does not show them
and a reload starts at `at=` again.

No tile carries a badge or a status square of the seed's, and the settings
space's own tiles have none. The ops space's one tile has a green square, a
status an admin wrote in the registry: the home page draws what the registry
answers. A badge or a status written on a tile in `?view=settings` (tiles,
edit) shows on the home page the same way.

The bell holds five notices from two addons, two unread. One body carries
markup, to show it renders as text; one has lines, one is as long as a body
may be; one link leads into the shell (opening it reads the notice and routes
there), and one leads off the instance, which the bell does not offer to open.
Read one, **Mark All Read** and delete play out as portal-api answers them:

    http://localhost:8792/?view=shell&notices=none   # no notices yet
    http://localhost:8792/?view=shell&notices=down   # a portal-api that does not answer: the panel says so
    http://localhost:8792/?view=shell&notices=old    # a portal-api without notices: no bell

The mock keeps its state in memory; restart it for the seeded state.

The browser tests (`npm run test:browser`, `../browser/`) give each test a mock
of its own, on a free port: a test takes `test` from `browser/test.ts`, whose
`mock` is that one's address, and the page's requests reach it by the
`x-mock-port` header. What one test changes there, no other sees.

The registry fixture mirrors what migrations 002/003/004 actually seed — every
seeded app has an **empty** `proxyUrl`, which is the state that made the
`embeddable` column worth adding: nothing in a fresh install can be hosted
inside the portal shell, and before this the console could not even show that,
let alone set it. One app carries a `proxyUrl` so both states render.

Add a view by importing it in `main.tsx` and giving it a `?view=` key.
