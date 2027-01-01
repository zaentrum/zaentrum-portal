# zaentrum-portal

The portal of zaentrum: the shell a person signs in to, the launchpad of spaces and tiles
the apps open from, and the admin's consoles (settings, operator, People, mail, alerts, backups,
storage, logs, events, database, export). Two components, each its own image: the front end (React, Vite,
TypeScript), served by nginx under `/portal/`, and portal-api in `server/` (Go), the registry
of apps, spaces and tiles behind `/api/portal`, which also keeps invites, the notices
addons post and the platform's alerts. The front end reads the sign-in service from the platform's `GET /api/config`
(chino-api answers it) and calls portal-api; portal-api uses Postgres, the sign-in service,
the cluster's API, Kafka, chino-api and katalog-manager.
How a change is proposed and what a pull request has to pass is in the
[guide to contributing](https://github.com/zaentrum/.github/blob/main/CONTRIBUTING.md);
what may be built is in [building from the specification](https://github.com/zaentrum/zaentrum/blob/main/AGENTS.md).

## Build

```sh
npm ci
npm run build                        # tsc -b && vite build -> dist/
(cd server && go build ./...)
docker build -t zaentrum-portal .    # the front end: nginx-unprivileged on 8080, under /portal/
docker build -t portal-api server    # portal-api: distroless, on 8080
```

The front end's tests need Node 22.18 or later (the workflow uses 22; the image builds on
`node:20-alpine`). portal-api needs Go 1.24 (`server/go.mod`). The design system comes from
the tarball in `vendor/`, not from a registry.

## Test

As `.github/workflows/build.yml` runs them, in its jobs `build`, `browser`, `scripts`, `server-list` and `server-tests`:

```sh
npm ci --no-audit --no-fund && npm run build && npm test   # node --test src/lib/*.test.ts
docker build -t zaentrum-portal . && bash scripts/check-image.sh zaentrum-portal
npx playwright install chromium && npm run test:browser     # browser/*.spec.ts, against the harness
cd server && export CGO_ENABLED=0 && go build ./... && go vet ./... && go test ./...
```

CI runs the server's tests in the groups of `.github/testgroups.py`; `server` is green only if all of them are.
One group: `cd server && CGO_ENABLED=0 python3 ../.github/testgroups.py run runner-1of4 "$TMPDIR/ran.json"`.

`npm run test:browser` starts the harness's page itself (see Run it) and, for the start-up
on plain http (`browser/plain-http.spec.ts`), the app's own dev server, on ports 8892 and
8893; `BROWSER_PORT` and `BROWSER_APP_PORT` move them. Each test starts a mock of its own on
a free port: a spec takes `test` from `browser/test.ts`. `browser/fonts.spec.ts` builds the
app and loads it with every other host blocked: the two typefaces are the portal's own
(`src/fonts.css`, the pinned `@fontsource-variable` packages, licences in `public/licenses/`),
and its page asks no other host for them (T.C5).
`scripts/check-image.sh <image>` starts the image and asks its web server: the page,
`/healthz`, and the redirect to `PUBLIC_ORIGIN`. It needs docker and curl.

The store's tests (`server/internal/store`) run the migrations and statements against a
disposable Postgres named by `PORTAL_TEST_DATABASE_URL`, and drop the registry's tables
first. Without it they skip, unless `CI` is set: then they fail. The workflow gives them
`postgres:16-alpine`:

```sh
PORTAL_TEST_DATABASE_URL='postgres://portal@localhost:5432/portal_test?sslmode=disable' go test ./...
```

`scripts/check-scripts.sh <image> <folder>` runs the tests of a script's process in
portal-api's image, confined as its pod is, and `scripts/check-script-start.sh <folder>`
shows what portal-api does before such a process has its locks on; the job `scripts` runs
both on two machines and two kernels. They need docker, and Linux with strace.

## Run it

The harness renders the real views against recorded answers, with no cluster, no sign-in
service and no portal-api:

```sh
node harness/mock-server.mjs &             # a stand-in portal-api on :8791
npx vite --config harness/vite.config.ts   # http://localhost:8792/
```

`?view=` picks the view: none for the operator console, `settings`, `launchpad`, `people`,
`shell`, `app` (the app's own routes and sign-in screens), or `invite&token=<token>` (the
mock logs an open invite's token at start).
`MOCK_PORT` moves the mock and the proxy to it, `HARNESS_PORT` the page.
[harness/README.md](harness/README.md) lists every state the mock plays.

portal-api runs on its own against any Postgres, on `SERVER_PORT` or `PORT` (default 8080),
and applies its migrations at start:

```sh
cd server && PG_URL='postgres://localhost:5432/portal' go run ./cmd/server
```

Without `OIDC_ISSUER` (or with `AUTH_DISABLED=true`) it checks no token: every caller is an
admin. Outside a cluster the operator console reports unavailable, without `KAFKA_BROKERS`
the events console. From the root, `MOCK_PORT=8080 npx vite --config harness/vite.config.ts`
shows the harness's views against it. `server/internal/config/config.go` lists every variable
but `PORTAL_NAMESPACE`, which `server/internal/k8s/client.go` reads where the pod's own
namespace cannot be read, as outside a cluster.

`npm run dev` serves the shell at `http://localhost:5173/portal/` with no proxy, so it stops
at "sign-in failed": the sign-in service comes from `/api/config`, else `VITE_OIDC_AUTHORITY`,
else `/auth/realms/zaentrum` on the page's origin. On the platform all of it is one origin,
as in the reference demo ([how it is deployed](https://github.com/zaentrum/zaentrum/blob/main/docs/reference-demo.md)).

## A script's process

`server/internal/script` runs the code of an automation's script step (R.C35) in a process of
its own: portal-api's binary with the one word `script`, which `main` looks for before
anything else. Three things start one: a run at a step of the kind `script`
(`server/internal/runner/scriptstep.go`), the reading of a draft's codes, and a try
(`server/internal/api/automationscripts.go`). portal-api runs an empty script at its start
where automations are on and logs `scripts: ready`, or `scripts: none runs, ` and why.

- **One start** (`host.go`, `child.go`): empty environment, a pipe each way. The process puts
  its locks on, says so, is looked at from outside, gets one job, gives one result and is
  ended. It waits for no call: a script that asks for a plan or a call has ended with that, and
  begins again with the answers it got so far.
- **One runs at a time** (`turns.go`), and the runs take turns: whichever had the place comes
  after all others that wait, however many scripts of its own wait. A try is a run of its own.
  A code that is only read goes before the runs, but not twice in a row before one that waits.
- **The locks** (`lock_linux.go`, `filter_linux.go`): no-new-privileges; a seccomp filter on
  every thread that names the calls Go's runtime needs and ends the process at any other;
  limits of the kernel (memory, descriptors, file size, processor time, no dump); from outside
  5 seconds, 64 MiB and 16 threads (`limits.go`). One that doesn't have them within 10 seconds
  never began: `script-error`, `start: 10s`. There is no weaker form: where one lock can't
  be put on or isn't seen from outside, no script runs. They need Linux 5.9, amd64 or arm64.
- **A new version of Go or of `golang.org/x/sys`** may make a call the filter doesn't name:
  every script then ends with `lock: a call to the system`, and the job `scripts` is red. Add
  the call to `calls` only if it opens, connects to, starts and reaches nothing.
- **Built without cgo**, as the image is (`CGO_ENABLED=0`): a build with it runs no script.
- **On another system** no script runs. For the tests alone, the tag `scriptsunlocked` runs
  the process without locks: `go test -tags scriptsunlocked ./internal/script`.
- **The pod** needs 352 MiB: portal-api's 256 and the 96 the kernel lets a script's process
  write to (64 of its own, looked at every 50 ms, and 32 of a table Go reserves). In a smaller
  container no script runs. The room matters: where a pod's memory runs out, its container may
  end as a whole, portal-api with it.
- **Near a limit** of memory or time (5 seconds by the clock), the same input may be over it
  once and not the next time.
- **The language** is Starlark (`language.go`), `go.starlark.net` at a fixed commit, its
  licence in `public/licenses/`.
- **In a run** what a script asks for stands in the log as `wants`, and is made as an action's
  plan or call is, with its key, its tries and its checks; then the script begins again with
  the answers so far. A restart goes on the same way. A script that asks for something else than
  the log has, or for less, ends there: `script-error`. A call of a command that declares a plan
  goes by the plan the script was given for the same inputs, once; without one it is refused.
  Once the script has sent a change, an earlier plan counts for no `done` and no `stop`: a
  call it would end is refused as one without a plan (R.C54).
  The plan has no age: after a pause of any length the call goes by it, as an action's call that
  the pause held is sent as it was written. What was sent is sent again for 6 days (`mostSending`).
- **What it is given** is a map: `start`, `setting`, `run` with `id` and `began` (UTC), in a
  loop `item` and `index`, and the answer of each step before it under the step's id. Past
  256 KiB the step fails with `over-limit`, and its details name the size of each part.
- **A code its language can't read** is the problem `code` of a draft, at its line, and keeps it
  from being published. The code is read in such a process too. Where that takes longer than 10
  seconds or its process broke, nothing is said of it, and publishing and approving answer
  `unavailable`; one that ships is left out as `unread` and tried again after 1, 2, 5 and then
  every 10 minutes. Only where no script runs on this system (`Result.None`: another system, a
  build with cgo, a pod too small) is a code taken unread.
- **A try** (`POST /api/portal/automations/{name}/try`) starts a step's script with what a run
  gave it. It calls nothing: an ask the run has no answer to ends it and is answered as `ask`.
  A `text` sent with it may ask for the `calls` of that step in the draft; without a `text`, or
  where the draft has no such script, those of the run hold.

## Runs that begin runs

The runner (`server/internal/runner`) begins a run inside another at a step of the kind `flow`
(`innerstep.go`, R.C48), and one after a failure by a start of the kind `failed` (`failures.go`,
R.C50). The palette says of each automation a step may run what it takes and which automations
it leads to (`runs`), so that the editor offers none that would close a circle.

- **An inner run is a run of its own**: its own log, approval, place and passes. It is made in the
  change that writes its id into the outer log (`runs`), one for each try of the step, which the
  index `automation_runs_outer` holds too. The outer run gives its place back while it waits.
- **How it ended** is read from its row and written into the outer log (`ran`) before anything
  else is done; `outer_knows` says that it is. An inner run is kept until then.
- **An outer run that ends, is stopped, or whose step is over its `limit`** writes the stop of
  every run inside it in the same change (`stopInner`), with the reason `outer-ended`. Whoever has
  one of those ends it.
- **Five at most** stand inside each other (`MostDeep`), the outermost counted. A run that would
  close a circle of automations that wait for each other is not begun (`GoesRound`). Publishing
  says both before, as `too-deep` and `goes-round` (`server/internal/api/automationflows.go`).
- **What the inner automation takes** is held to its start twice: as the outer one is published,
  and by `Taken` (`takes.go`) as the run begins, as another version may be approved by then.
- **A failure is given once** to each automation that starts by it: the row of
  `automation_failed_starts` is written in the change that begins the run. A run a failure began,
  and one inside it, gives none (`by_failure`). The limits are those of a start by a fact.
- **Two locks at once**: a change that begins an inner run locks the inner automation's row, then
  the outer run's, then `innerLock`. One that stops an inner run has the outer run's row and takes
  the inner one's without waiting; where it is held the change is made again.
- **A run says what has to be read for it** (`reads`, the number of a migration), and a portal-api
  what it reads (`runnerReads`, `store/automations.go`). The database lets one that reads less
  neither count a fault against the run nor end it as `runner-stopped`. A new kind of run or of log
  entry raises both.

A run that failed is run again by an admin (`POST /api/portal/automation-runs/{id}/again`, R.C50),
within 7 days of its end. That is a run of its own too (`again.go`, `againlog.go`).

- **Everything it needs of the older run is in its own log**: `kept` for a step that ended, `held`
  for what a step that goes on had asked for and got, then `from`, which says where each line goes
  on. The older run is only read, and may be cleared away after.
- **The long texts are copied by the database** (`AddAgain`) and never read here, up to the 256 MiB
  a run keeps. The copy is made first in its change, and the automation's row is locked after it
  (`May`), so nobody waits for the copy. Inside another run one is copied at a time.
- **A call nobody knows the end of** is sent again as it was, with the key of the run that made it
  first (`Origin`); that run's names are in the pass, and the new run beside them as `again`. 6 days
  after it was first sent it is not: then it is a new call, and the admin is told before.
- **A call that sends nothing** (`confirm.done`) says so in its entry (`nothing`). It is answered
  `null` also where the portal-api that was to make it went, and is never told as repeated.
- **What is told is what is done**: `GET …/again` answers `repeated`, `missing` and the digest
  `told`, and the press sends that back. Where anything of it changed, nothing begins.
- **A step that begins anew tells every call it made** that changes something (`againcalls.go`):
  answered ones as `done`, the others as `unknown`. So does an inner run that begins anew, with
  every run again of it and all inside those. What isn't done again, what was told and isn't done
  yet, and the runs inside it came from are handed on in the log (the text `older` of `from`).
- **A run inside whose log was cleared away** closes no way, as keeping goes by each run's own end:
  where it begins anew the look says that its calls are not known any more (`cleared`, `unknown`).
  `log-gone` is for the log of the run itself, and of a stopped run again of it.
- **What was read of the runs below is what holds at the press**: all that were made because of this
  one or of those before it, however deep, and how each stands (`readsBelow`). `May` holds them and
  reads them once more: where one is there or stands otherwise the press is refused as `changed`,
  or as `run-again` where one goes on.
- **What is missing** is found for each line that goes on, each item and branch that has not begun,
  and in the runs inside (`againmisses.go`): the run, the step and the value's name. What a script
  reads is not known.
- **One run again for one run**: the index `automation_runs_again` holds it. One that was stopped
  doesn't count, and what it did is told to the next.
- **An inner run that failed** is run again as the outer one comes to that step, held to what was
  told of it. One that was run again by itself goes on from the last of those. While any goes on, the
  outer one is refused with `run-again`; and by itself an inner run is, once a newer one took its
  place (`NewerRun`) in any run again of the same outer one, before that or after, also a stopped one.
  One by itself keeps which run the first was inside (`again_outer`), as that one's row goes before
  its own. Where the outer one's row is gone too it is `log-gone`: nobody knows what took its place.
- **Who answered an ask** stays with the values that are kept: the start entry says what each may
  hold by the older version (`holds`, `flow.Keeps`), and every check of the new run asks that too.
- **It is about what the older one was about**, with the fact's columns, and doesn't count for the
  day's limit of starts by facts. `beside` names a run about the same that goes on.
- **Before a step that asks a model ships** (`model` is closed): approving an inner automation with
  `letsGo` under an outer one that asks a model is not refused yet.

## Testing a flow

An admin tests a draft or a version (`POST /api/portal/automations/{name}/test`,
`server/internal/api/automationtest.go`) and nothing is changed by it. The runner's steps are
the same as in a run (`engine.go`); a driver of its own carries them out (`trials.go`, `trial.go`).

- **Two locks** keep a test from changing anything. `signAndSend` signs nothing for a test but a
  request that reads as it is built (`readsOnly`): a GET without a body, or a POST of one GraphQL
  query. The address of either is read too, its path and its parameters, names and values, and the
  strings of JSON in them once they are decoded (`mayMutate`): where one is a GraphQL document with
  more than queries, or names a persisted one, or can't be read, the request is no read.
  What the definition, a value or the descriptor calls the command plays no part. And the pass
  says `test`, by which the service refuses everything else (`takePass`).
- **Only a service known to refuse is asked** (`refusesTests`): the catalog, portal-api, and an
  addon's command with `"test": true` in the descriptor. Of any other neither a read nor a plan.
- **A test goes by the declarations it began with.** Before each call all commands the text names
  are compared with them (`testCalls.changed`); where one is declared otherwise the test ends as
  `command-changed`, as an answer it has may be of other data than was said. What a test's
  judgement rests on belongs in `judged`.
- **What isn't called** is shown with its request and has the answer that is typed for the step,
  else that of the run the test goes by, at the same path and of the same command. Without either
  its path ends there as `not-called`, and `notCalled` counts those. `answerFrom` says `typed` or
  `run`. Of a run's failures only those that say what a service did are taken (`pastExits`), and an
  automation's inside only where its run ended.
- **It is no run.** It stands in tables of its own (`automation_tests`, migration 035, `_log` and
  `_texts` named and read as a run's by `OfTests`), so no count, list, limit, alert, start by a
  failure or older portal-api sees one. Something new that reads runs needs nothing for tests.
- **One process has it** and none takes it over. It says so every 5 seconds; after a minute of
  silence the next look, begin or keeping ends the test as `runner-stopped`. Every write and every
  pass asks first whether the test still goes on.
- **Its limits**: one for an admin and 3 in all, over every portal-api; 10 minutes (`TrialLasts`);
  the steps, answers and texts of a run. A wait isn't waited for, so it doesn't let a loop begin its
  1,000 steps anew. A read's end (`until-done`) is looked at once.
- **It is there for a day** after its end; keeping then takes it away with its texts.
- **A new kind of step** needs its place in `goingTrial.do`, in `typedAnswer.of` and in
  `TestATestOfEachKindOfStep`. A new way to call a service has to go through `signAndSend`.
- `TestRandomTestsChangeNothing` tests 600 random flows against services that take no notice of
  `test` and declare their commands otherwise between a plan and its call. What changes something
  there say the services' own routes and fields (`tookCall.changes`), not the lock's words: a new
  command of `testCatalog` that changes something has its field in `changing`.

## Automations from a terminal

What `zae` does with automations is declared in `server/internal/api/automationcommands.go`,
`automationreading.go` and `automationchanging.go`, on the routes the pages use (R.C40). None of
these is open to an automation unless `portalOpen` names it.

- **A command that changes something shows what it changes** before it asks, and its call is held
  to it: the plan is the page's read with `for=<command>`, which answers `seen`, the call sends it
  back (`confirm.bind`), and the route refuses `changed-meanwhile` where something else holds by
  then (`stillSeen`). A draft goes by its revision, a run again by `told`, and read-all's `seen`
  names the notices it counted with their numbers: where one of those holds otherwise none is marked.
- **A page's requests do what they did**: what a terminal needs of a route is a member or a query
  parameter that no page sends.
- **`automations resume` is another command to a pass** (`forPass`): it asks nothing of one.

- **A refusal** has `error`, `values`, `{}` where it has none, and `message`, for a terminal alone,
  with no person's name (`automationmessages.go`). A code that a page has a word for says that word,
  and any other says the terminal's own; a new code needs its words there
  (`TestEveryRefusalHasWords`) and its place in `src/lib/terminalWords.test.ts`.
- **A page shows no `message` of these routes**: `problemOf` takes it off (`src/lib/terminalWords.ts`),
  by a code without `_`. So a code here has none, and one of another route with `values` has one.
- **What the page composes** of several members a terminal prints from one: `text` and `showsLine`
  (`automationtext.go`), written as `src/lib/automations.ts` writes them, one value to a column and
  none joined to another. A change there is a change here. So is a field's word: `placeOf` and its
  words stand in `automationplaces.go` too, and both read `testdata/places.json`.
- **`key`** is passed on by discovery alone and stays out of an addon's manifest and its hash.

## A hosted console's stylesheet

A console the shell hosts at `/app/<key>` brings `console.css` beside its bundle. The shell
links it while the console is open and takes it out when the person leaves
(`src/apps/consoleSheet.ts`), so the shell's own pages never carry a console's styles. While
a console is open its sheet comes after the shell's and wins a tie, also for the top bar:
a console built on another version of the design system can restyle the bar on its own page,
and only there, until the shell shares its one copy with its consoles (H.C21). The harness's
`/app/<key>` is a stand-in that links the example addon's sheet the same way, without a
remote's bundle.

## What the tests leave unchecked

- The views: the front end's tests cover the functions in `src/lib`, and the browser tests in
  `browser/` the shell, the launchpad and the people console against the harness's mock; the
  settings and operator consoles and the invite page are otherwise looked at in the harness,
  by hand; the logs, events, database and export consoles (`src/debug/`) have no harness view.
- Sign-in: no test in the workflow meets a real sign-in service. `TestAgainstARealKeycloak`
  (`server/internal/people`) runs only with `PORTAL_TEST_KEYCLOAK_URL` and
  `PORTAL_TEST_KEYCLOAK_SECRET`; the workflow runs its rules against the fake in
  `server/internal/keycloak/kctest`.
- The cluster and Kafka: the operator console runs against a fake
  (`server/internal/k8s/k8sfake`), the event tap without a broker.
- `server/cmd/server`'s tests see the process begin and end with its runner of automations and
  its scripts, and nothing else of it.
- A script's process: the kernels are those of the workflow's machines, the container is
  docker's with its own profile and one that refuses a call. Not tried: a kernel before 6.8,
  another container runtime, a fault in the kernel itself, and what a script could learn from
  how long something takes.
- `server/internal/chino`'s deletion calls have no tests; its lock
  calls (the security tab, P.C14) run against a stand-in of chino-api's admin lock routes,
  never a real chino-api. A user's credentials are listed and deleted against the fake
  Keycloak; `TestAgainstARealKeycloak` lists a password, but no second factor is set up
  and removed in a real one. An account's roles of realm-management are read as its
  effective ones, by realm-management's id, which the people client learns from its own
  service account's role mappings; that is checked against the fake alone.
- The routes for the apps run against a stand-in addon and a stand-in katalog-api, which
  answer as the tests say; no test meets a real addon, the real catalog, or an app.
- The pass's key is read from a file a test writes and changes, never from a Secret the
  kubelet mounts; the passes are checked as an addon checks them, with go-jose, and the
  sample addon's own check is tested in its repository, not against this portal-api.
- A pull request publishes neither image; `image-api.yml` builds portal-api's on
  main when `server/` changes, and on a release tag. A pull request starts the front end's
  image for `scripts/check-image.sh`; portal-api's holds the tests of a script's process,
  and is never started as portal-api.
- `npm run lint` (oxlint) is not in the workflow; `preview.html` and `preview/` are in
  neither the build nor the type check.

## Before a pull request

The design system is vendored: `package.json` installs the tarball in `vendor/` by `file:`,
and `package-lock.json` holds its sha512. A new tarball goes in with both files updated by
`npm install`. `npm ci` on a fresh runner fails with `EINTEGRITY` when they differ; a local
npm cache can hide that by installing the copy it already holds. `npm test` compares the two
(`src/lib/designSystem.test.ts`), and names the version the portal builds on: a new version
changes it there too.
