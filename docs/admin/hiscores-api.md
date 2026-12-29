# Hiscores API

`hiscore` is a public, read-only JSON API over player hiscore data. It is a
**goscape extension** with no equivalent in upstream Engine-TS, which never
serves hiscores over HTTP — only writes them during login. This page covers
enabling the module, its endpoints, and the operational details that matter
for running it behind a gateway.

## What it is

Hiscore data is written by the `login` module on every player logout. This
module never writes; it only reads the central database's hiscore tables and
renders them as JSON.

Anybody may call it, without registering, up to a limit for each address.
Software that people have registered in the
[developer portal](developer-portal.md) sends a token and has a higher limit of
its own: see [Tokens](#tokens).

The hiscores change when a player logs out. Software that wants to know about a
new level at once reads [the event feed](event-feed.md), and how one player got
to where they are is in [their own data](player-data.md), for software they let
see it.

Visibility is filtered **twice**:

- **At write time** — `login` skips accounts with a staff level above 1 and
  accounts that are currently banned. A staff or currently-banned account's
  stats are never exported on logout.
- **At read time** — every query re-applies the same predicate (not staff,
  not currently banned).

The read-time filter is deliberate, not redundant: it is what makes a ban
take effect on the boards **immediately**, rather than waiting for the
banned player's next logout to re-export — which, for an already-logged-out
account, might never happen. An account hidden by either rule reports
identically to an account that has never played; the API does not
distinguish "banned" from "unknown" in its responses.

## How players are named

Every reply that names a player does it with both an id and a name:

```json
{ "id": "6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41", "name": "Zezima" }
```

**Software that remembers players should store the `id`.** It is a random
UUID that is the player's for good and is never given to anybody else. A name
is what the player is called now, and may change.

The id says nothing about the player. In particular it is not the number the
server keeps for the account (`account.id`), which would tell how many
accounts there are and which came first; the API never gives that number away.
The database makes the id: existing characters are given one when the schema
is upgraded, new ones when they are created. It is the column `public_id` of
the `account` table, should you need to look somebody up by hand.

## Enabling it

Add a `hiscore:` block to the config file and set `enable: true`:

```yaml
hiscore:
  enable: true
  profile: main
  http_listen_address: 127.0.0.1
  http_listen_port: 8082
```

See the [Config reference](config-reference.md) for every `hiscore.*` key at
its default. The module needs the **central database** — the same
`database:` block used by `login`, `friends`, and `account`. In the
[module dependency graph](index.md#module-dependency-graph), `hiscore`
depends on `database`, which brings the schema up to date (including the
index migration described in [Pagination](#pagination)) before any
database-using module starts.

Run it standalone with:

```bash
CGO_ENABLED=0 go run -trimpath ./cmd/goscape \
  --config.file examples/bundled/goscape.yaml \
  --target=hiscore
```

`--target=hiscore` starts only the `database` anchor and the `hiscore`
module — no world, login, friends, or account server. It also runs as part
of `--target=all` (the default), alongside every other module. See
[Choosing which modules run](configuration.md#choosing-which-modules-run-target)
for how `target` and each module's `enable` key combine.

## Tokens

A caller may send a token with a request:

```bash
curl -H "Authorization: Bearer $TOKEN" https://api.example.com/v1/skills
```

Software gets one from the account portal for the credentials it has in the
developer portal ([how](developer-portal.md#apps-and-their-credentials)). The
token decides which limit the request counts towards, and nothing else: the
replies are the same with and without one.

**A token that is not good is an error, not the same as no token.** It is
answered with `401` or `403`, so that whoever wrote the software notices.

!!! warning "If something in front of the API sends its own `Bearer` tokens"
    An `Authorization: Bearer` header used to be ignored, and is now taken for
    one of these tokens. A gateway that lets people in by tokens of its own has to
    remove the header before it passes the request on, or every request is a
    `401`. Other kinds of `Authorization` header are still ignored.

## The test environment

The same API is served under `/test`, such as `/test/v1/leaderboards/attack`, with
made-up players, for people to try their software out. It is always there when the
module runs, and touches neither your database nor your players. There are 120 of
them, `Tester 001` to `Tester 120`, and they are the same on every server, so tests
can rely on them: `Tester 001` leads every board, and `Tester 040` and
`Tester 041` have the same experience.

It takes the tokens of *test* credentials and production takes those of
*production* credentials; the other way round is a `403`.

## Limits

| Who asks | Limit | Setting |
|---|---|---|
| One address without a token | 120 requests a minute | `hiscore.backstop_rate`, `0` for none |
| One app, in production | What it was given, 600 by default | `developer.apis.hiscores.per_minute`, or an administrator |
| One app, in the test environment | 60 | fixed |
| All apps together that no administrator has set a limit for | 6000 | `hiscore.shared_app_rate`, `0` for none |

**Behind a reverse proxy, name it in `hiscore.trusted_proxies`**, or all your
callers share the limit of one address: see
[Behind a reverse proxy](#behind-a-reverse-proxy).

A request over a limit is answered with `429` and `Retry-After`. The limits are
counted by each process for itself: with two of them behind a load balancer, an app
gets up to twice as much.

## Endpoint reference

Every endpoint is `GET`-only and served under `/v1`, and under `/test/v1` for the
[test environment](#the-test-environment): three that return
hiscore data, and one that returns the API's own description.

### `GET /v1/openapi.yaml`

The API describes itself in [OpenAPI](https://www.openapis.org/) 3.0: every
endpoint below, its parameters, each response and the error shape, in a form
that client generators, API browsers and gateways can read.

```bash
curl http://localhost:8082/v1/openapi.yaml
```

The document is built into the server, so it always belongs to the version
that is answering. The server's tests validate every real response against
it, which means a field cannot be added to or dropped from a response
without the document changing too. In the source tree it is
`modules/hiscore/openapi.yaml`.

New fields can appear in a response at any time, and new error codes can be
added, so a client must ignore what it does not know. What the document already
describes is not renamed, dropped or given another meaning: every change to it
is compared with the version before. If version 1 is ever to go, every reply
says so at least 30 days ahead, in the headers `Deprecation` and `Sunset`:
see [Ending an API](developer-portal.md#ending-an-api).

Two things to know when you hand it to a tool:

- The page size limits (`limit` default 25, maximum 100), the depth limit on
  `offset` (500000) and the cache lifetime (60 seconds) are written into it
  as the **default** values. If you changed `hiscore.default_limit`,
  `hiscore.max_limit`, `hiscore.leaderboard_max_rank` or
  `hiscore.cache_max_age`, the server enforces your values and the document
  still shows the defaults.
- Its `servers` are `http://localhost:8082` and the same with `/test`, and its
  `tokenUrl` is at `http://localhost:8081`. Point your tool at the addresses you
  publish the API and the account portal at. The developer portal serves the
  document with your addresses in it, at `/apis/hiscores/openapi.yaml`.

Like every other endpoint it is public and counts against the rate limit.

### `GET /v1/skills`

Lists every board the API serves.

```bash
curl http://localhost:8082/v1/skills
```

```json
{
  "skills": [
    { "type": 1, "name": "attack" },
    { "type": 2, "name": "defence" },
    { "type": 3, "name": "strength" },
    { "type": 4, "name": "hitpoints" },
    { "type": 5, "name": "ranged" },
    { "type": 6, "name": "prayer" },
    { "type": 7, "name": "magic" },
    { "type": 8, "name": "cooking" },
    { "type": 9, "name": "woodcutting" },
    { "type": 10, "name": "fletching" },
    { "type": 11, "name": "fishing" },
    { "type": 12, "name": "firemaking" },
    { "type": 13, "name": "crafting" },
    { "type": 14, "name": "smithing" },
    { "type": 15, "name": "mining" },
    { "type": 16, "name": "herblore" },
    { "type": 17, "name": "agility" },
    { "type": 18, "name": "thieving" },
    { "type": 21, "name": "runecraft" }
  ]
}
```

This endpoint lists only the 19 enabled per-stat boards; `overall` (type 0)
is **not** among them — it is an aggregate over every stat rather than a
stat itself. It is what `/v1/players/{player}` returns as `overall`, and it
is still a valid `{skill}` path value for `/v1/leaderboards/{skill}` (see
below) — a client wanting an overall leaderboard must know the name
`overall` out of band, because enumerating `/v1/skills` can never surface
it.

Every listed `type` is the underlying stat index **+ 1** (e.g. `attack` is
stat index 0, board type 1). The values are not contiguous: `type` 19 and
20 do not appear — those two 2004-era reserved stat slots are never
enabled, so the write path never exports them and this endpoint never
lists them. `runecraft` (stat index 20) is board type 21. Select a
leaderboard by `name`, not by `type`.

### `GET /v1/players/{player}`

A player's card: overall standing plus one row per enabled skill. `{player}`
is the player's id or their name. In a name, case, spaces and underscores do
not matter.

```bash
curl http://localhost:8082/v1/players/Zezima
curl http://localhost:8082/v1/players/6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41
```

```json
{
  "player": { "id": "6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41", "name": "Zezima" },
  "profile": "main",
  "overall": {
    "type": 0,
    "name": "overall",
    "ranked": true,
    "rank": 1,
    "level": 1247,
    "xp": 41346969,
    "updatedAt": "2026-08-18T22:14:03Z"
  },
  "skills": [
    {
      "type": 1,
      "name": "attack",
      "ranked": true,
      "rank": 5321,
      "level": 99,
      "xp": 13034431,
      "updatedAt": "2026-08-18T22:14:03Z"
    },
    {
      "type": 21,
      "name": "runecraft",
      "ranked": false,
      "rank": null,
      "level": null,
      "xp": null,
      "updatedAt": null
    }
  ]
}
```

(Only 2 of the 19 `skills` entries are shown above for brevity; a real
response always lists all 19, in stat order — see
[Sparse skills](#sparse-skills) for why `runecraft` here is `ranked:
false`.)

`profile` accepts an optional `?profile=` query parameter, defaulting to
the module's configured `profile`. An id or a name with no visible standing —
whether unknown, or hidden by the ban/staff filter — returns a `404`:

```bash
curl -i http://localhost:8082/v1/players/NoSuchPlayer
```

```json
{
  "type": "about:blank",
  "title": "Not Found",
  "status": 404,
  "detail": "No player of that id or name has a standing to show.",
  "code": "PlayerNotFound",
  "retryable": false
}
```

See [Errors](#errors).

### `GET /v1/leaderboards/{skill}`

One page of a board, `{skill}` being any of the 19 names listed by
`/v1/skills` plus `overall`, which `/v1/skills` deliberately omits (see the
note under `GET /v1/skills` above for why).

```bash
curl 'http://localhost:8082/v1/leaderboards/attack?limit=3'
```

```json
{
  "skill": "attack",
  "profile": "main",
  "entries": [
    {
      "rank": 1,
      "player": { "id": "6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41", "name": "Zezima" },
      "level": 99,
      "xp": 20000000,
      "updatedAt": "2026-08-18T22:14:03Z"
    },
    {
      "rank": 2,
      "player": { "id": "b0a4c1de-7f2b-4c0e-8d39-52a6e1f0c7d4", "name": "Woox" },
      "level": 99,
      "xp": 19850000,
      "updatedAt": "2026-08-17T09:02:11Z"
    },
    {
      "rank": 3,
      "player": { "id": "2d9e6b13-08c5-4f7a-a1be-c94f3d7e5a60", "name": "Suomi" },
      "level": 99,
      "xp": 18420000,
      "updatedAt": "2026-08-16T14:55:47Z"
    }
  ],
  "nextCursor": "eyJ2IjoxODQyMDAwMDAsImQiOiIyMDI2LTA4LTE2VDE0OjU1OjQ3WiIsInAiOiIyZDllNmIxMy0wOGM1LTRmN2EtYTFiZS1jOTRmM2Q3ZTVhNjAiLCJyIjo0fQ"
}
```

`nextCursor` is only populated when the page returned a full `limit` rows
(i.e. more may follow); it is empty at the end of the board. See
[Pagination](#pagination) for `offset` vs `cursor`.

!!! warning "Out-of-range parameters are rejected, never clamped"
    A `limit`, `offset` or `cursor` outside what is allowed is rejected with
    `400` and the code `InvalidParameter`; `detail` says which one and what it
    may be. The API never silently clamps a value to the nearest valid one.

A `{skill}` that is no board is a `404` with the code `SkillNotFound`.

Skill names in `{skill}` are matched exactly, lower-case — unlike a name
on `/v1/players/{player}`, which is normalized. `/v1/leaderboards/Attack` is
therefore a `404`, not a case-folded match to `attack`. This is a
deliberate API contract, not a bug: case-sensitive skill selectors are
reasonable, they are just asymmetric with the player-name path.

## XP units

**The API always returns whole XP. The central database stores XP as
fixed-point tenths (×10).** Every `xp` field in every response above has
already been divided by 10. If you are cross-checking against a raw
database read of the hiscore tables, or against a save file, remember to
divide by 10 first, or you will be off by a factor of ten.

## Sparse skills

`/v1/players/{player}` always lists all 19 enabled skills, in stat order, so
a consumer can render a fixed table without special-casing absence. But not
every skill has real data: the write path only exports a per-stat row once
the skill's **base level reaches 15**. A skill below that threshold has
never been written to the hiscore table for that account, so the card is
genuinely sparse.

A missing skill is represented as:

```json
{ "type": 21, "name": "runecraft", "ranked": false, "rank": null, "level": null, "xp": null, "updatedAt": null }
```

`ranked: false` and all four value fields `null` together mean "this
player has never crossed the level-15 export threshold for this skill" —
not zero XP, not an error.

## Pagination

`/v1/leaderboards/{skill}` supports two paging modes, mutually exclusive
(`400` if both `offset` and `cursor` are supplied):

- **`offset`** — zero-based, for random access ("jump to page N"):
  `?offset=200&limit=25`.
- **`cursor`** — an opaque token from a previous response's `nextCursor`,
  for bulk sequential reads: `?cursor=<token>&limit=25`.

!!! warning "Bulk readers must use cursors, not incrementing offset"
    `OFFSET` is **O(offset)** per SQL query — the database still has to
    walk and discard every earlier row — so paging through an entire board
    by repeatedly incrementing `offset` is **quadratic** overall. Cursor
    paging seeks directly from the last row's position and is **linear**.
    Any integration that walks a full board must use `cursor`, not
    `offset`.

Offset paging is also bounded: `offset + limit` must not exceed
`leaderboard_max_rank` (config key `hiscore.leaderboard_max_rank`, default
`500000` — the deepest rank the hiscores display reaches by offset). This
is a product boundary, not a safety valve you can raise your way around
for bulk reads; going past it returns `400`:

```json
{
  "type": "about:blank",
  "title": "Bad Request",
  "status": 400,
  "detail": "offset and limit together must not exceed 500000. Page with cursor to read further.",
  "code": "InvalidParameter",
  "retryable": false
}
```

Cursor paging has no such ceiling. Out-of-range `limit`/`offset` values
(e.g. `limit` outside its valid range, negative `offset`) are rejected
with `400` the same way — never silently clamped to the nearest valid
value.

An additive index migration is what makes both paging modes an index range
scan rather than a sort; it changes no existing table shape and touches no
write-path behavior. It runs automatically as part of the `database`
module's startup migrations — see
[Back up the database before migrating](operations.md#upgrading-the-binary).

## Errors

Every error has the same shape, the "problem details" of
[RFC 9457](https://www.rfc-editor.org/rfc/rfc9457), and is sent as
`application/problem+json`. Two of its fields are for programs:

- **`code`** names what went wrong and does not change. Decide on this, not on
  `detail`, which is for a person and may be reworded.
- **`retryable`** says whether the same request may succeed later. When it is
  `false`, the request has to change first.

| Status | `code` | What it means |
| --- | --- | --- |
| 400 | `InvalidParameter` | A query parameter is not allowed; `detail` says which. |
| 401 | `InvalidToken` | The token is unknown or has run out. Get a new one. |
| 403 | `PermissionMissing` | The app has no access to this API in production, or the token was asked for without it. |
| 403 | `WrongEnvironment` | A token for the test environment was sent to production, or the reverse. |
| 403 | `AppPaused` | An administrator has stopped the app. Its page in the developer portal says why. |
| 404 | `PlayerNotFound` | No player of that id or name has a standing to show. |
| 404 | `SkillNotFound` | There is no board of that name. |
| 404 | `EndpointNotFound` | There is nothing at this address. |
| 410 | `VersionRetired` | This version of the API has [ended](developer-portal.md#ending-an-api). `detail` says what to use instead. |
| 429 | `RateLimited` | Too many requests. Wait as many seconds as `Retry-After` says. |
| 500 | `InternalError` | The server failed; the log says why. |

An error that a gateway answers with by itself, such as Kong's own rate limit,
has the shape that gateway gives it.

## Caching

Every successful response carries:

- `ETag` — a hash of the response body.
- `Cache-Control: public, max-age=N` (`N` = `hiscore.cache_max_age`,
  default `60s`).
- `Last-Modified`, on `/v1/players/{player}` and `/v1/leaderboards/{skill}`
  only (the most recent `updatedAt` among the rows returned) —
  `/v1/skills` omits it, since its content is build-static.

Send back `If-None-Match` with a previously-seen `ETag` to revalidate:

```bash
curl -i http://localhost:8082/v1/players/Zezima \
  -H 'If-None-Match: "kf3AbCdEfGhIjKlMnOpQrS"'
```

A match returns `304 Not Modified` with an empty body. Clients — and any
caching proxy in front of the module — should honour
these headers rather than polling on a fixed interval.

!!! note "A 304 still counts against the rate limiter"
    Revalidation is cheap for the database, but it is still a request that
    passes through the module's in-process rate limiter before the `304`
    is produced, so it still consumes one slot in the caller's rate-limit
    window.

Error responses are the opposite: they are always sent with
`Cache-Control: no-store`, since an error is per-caller and must never be
cached at a shared edge.

## GET-only

The API serves **`GET` only**. A non-`GET` request does not get an HTTP
`405 Method Not Allowed` — it falls through to the same catch-all handler
that serves unmatched paths, and gets the error an unknown address gets:

```bash
curl -i -X POST http://localhost:8082/v1/players/Zezima
```

```
HTTP/1.1 404 Not Found
Content-Type: application/problem+json
Cache-Control: no-store

{"type":"about:blank","title":"Not Found","status":404,"detail":"There is nothing to GET at this address. /v1/openapi.yaml describes what there is.","code":"EndpointNotFound","retryable":false}
```

There is no `Allow` header — the catch-all does not know the path was
otherwise valid, only that the method didn't match a registered `GET`
route for it. If you are writing a client, this is good news rather than a
gotcha: every error, `GET` or not, matched route or not, has the shape
described under [Errors](#errors). There is no transport-level exception to
special-case.

One other method has a use: with [`cors_origins`](#use-from-a-web-page) set,
browsers ask by `OPTIONS` whether they may send a request.

## Use from a web page

A browser does not let the script of one site read what another site answers,
unless that one says so. `hiscore.cors_origins` names the sites that may, by the
[CORS](https://developer.mozilla.org/docs/Web/HTTP/Guides/CORS) rules:

```yaml
hiscore:
  cors_origins: ["https://fansite.example.com"]   # or ["*"] for every site
```

It is empty by default: programs on a server or a phone can use the API then, and
scripts in web pages cannot. `"*"` gives nothing away, since the replies are
public anyway and no cookie is ever looked at. An entry is an origin as browsers
write it: a scheme and a host, a port only where it is not the usual one, and no
slash at the end. Anything else stops the server from starting.

A script can send a token, too, but should not have one: whoever opens the page
can read it. A page that needs an app's limit asks a server of its own, which
keeps the token to itself.

## Behind a reverse proxy

The API needs nothing special in front of it: any reverse proxy, ingress
controller or load balancer that speaks HTTP will do, for TLS and the host name.
There is one thing to set. Every request then comes from the proxy, so tell
goscape which connections are the proxy's, as CIDRs:

```yaml
hiscore:
  trusted_proxies: ["10.42.0.0/16"]
```

On connections from there, and on no others, the caller's address is taken from
`X-Forwarded-For`: the last one in it that is not such a proxy itself. Without it
the 120 requests a minute that one address has are shared by everybody.

!!! warning "This changes behaviour on upgrade"
    The limit used to go by the address in a `Forwarded`, `X-Real-IP` or
    `X-Forwarded-For` header, whoever sent it, so a caller got round it by
    writing another address into each request. If you have a proxy in front of the
    hiscores, the [event feed](event-feed.md) or the
    [player data API](player-data.md), set `trusted_proxies` for each when you
    upgrade. The settings `log_source_ips_header` and `log_source_ips_regex` are
    for the request log alone now.

With the Helm chart, `hiscoreIngress` publishes the API on a host name of its own,
with whatever ingress controller you have:

```yaml
hiscoreIngress:
  enabled: true
  className: traefik          # your controller's
  hosts:
    - host: hiscores.example.com
      paths:
        - path: /
          pathType: Prefix

goscape:
  hiscore:
    trustedProxies: ["10.42.0.0/16"]   # the controller's pods
    corsOrigins: ["*"]
```

## Deploying behind Kong

You need Kong for none of the above. This is for you if you run it already, or
want its cache or its other plugins in front of the API. `hiscoreGateway` has an
Ingress of its own, so the chart refuses it together with `hiscoreIngress`.

The Helm chart renders Kong **configuration only** — it deliberately does
**not** install Kong itself: Kong is a prerequisite, not a dependency of
the chart. Install the Kong Ingress Controller from its own chart first
(consult Kong's own documentation for the exact values for your
cluster/version; a typical install looks like):

```bash
helm repo add kong https://charts.konghq.com
helm repo update
helm install kong kong/ingress -n kong --create-namespace
```

Once Kong's CRDs (`configuration.konghq.com/v1`) are present in the
cluster, enable goscape's rendered configuration in `values.yaml`:

```yaml
hiscoreGateway:
  createGatewayConfig: true
  host: hiscores.example.com
  rateLimit:
    anonymousPerMinute: 60   # unauthenticated / anonymousConsumer callers
    consumerPerMinute: 600   # any registered consumer (partners), key-authed
```

`createGatewayConfig: true` without the CRDs installed, or without
`hiscoreGateway.host` set, fails the Helm render with an explicit `fail`,
rather than deploying half-wired routing. See
[Kubernetes with the Helm chart](deployment.md#4-kubernetes-with-the-helm-chart)
for the rest of the chart's deployment modes.

The routes cover `/v1` and `/test/v1`.

Set `goscape.hiscore.trustedProxies` to the network of Kong's pods with it, as for
[any proxy](#behind-a-reverse-proxy). Leave `goscape.hiscore.corsOrigins` empty:
Kong's own `cors` plugin answers browsers here
(`hiscoreGateway.corsOrigins`).

### Together with the developer portal

Kong's consumers and the developer portal are two ways to do the same thing. With
the portal, people get their credentials themselves, and you need no consumers in
Kong. Three things to know when both are in place:

- **An app is an anonymous caller to Kong**, since it shows its token to goscape.
  Raise `hiscoreGateway.rateLimit.anonymousPerMinute` above the limit your apps
  have, or Kong stops them first. Callers without a token are still held to
  `hiscore.backstop_rate` by goscape.
- **A reply from Kong's cache never reaches goscape.** It is not counted in the
  app's usage or towards its limit, and it is given out whatever the token. The
  data is public, so nothing is lost but the count.
- Kong's `key-auth` uses the header `apikey` and leaves `Authorization` alone.
  Another plugin for logging callers in may not: see the warning under
  [Tokens](#tokens).

### Worked example: onboarding a third-party consumer

1. Create the credential as a Secret — key material never lives in
   `values.yaml`:

   ```bash
   kubectl create secret generic hiscore-partner-a-key \
     --from-literal=kongCredType=key-auth \
     --from-literal=key="$(openssl rand -hex 32)"
   ```

2. Register the consumer in `values.yaml`:

   ```yaml
   hiscoreGateway:
     consumers:
       - username: partner-a
         credentialSecret: hiscore-partner-a-key
   ```

3. `helm upgrade` to apply, then call the API with the issued key. The
   request is now keyed by Kong consumer (`consumerPerMinute`, 600/min
   above) instead of the anonymous per-IP tier (`anonymousPerMinute`,
   60/min):

   ```bash
   curl -H 'apikey: <the key generated in step 1>' \
     https://hiscores.example.com/v1/players/Zezima
   ```

### DB-less Kong

A Kong instance running in **DB-less mode** is not configured by these
Kubernetes CRDs at all — DB-less Kong reads its entire configuration from
a declarative file, typically managed with
[decK](https://docs.konghq.com/deck/). The chart's rendered objects
translate directly: each plugin resource becomes a `plugins:` entry, each
consumer resource (plus its credential Secret) becomes a `consumers:`
entry with a `keyauth_credentials:` block, and the ingress resource
becomes a `services:`/`routes:` pair. `helm template` the chart to get the
rendered YAML, then hand-translate it into your decK config — the CRDs
themselves are inert against a DB-less Kong.

## Security posture

The module is **anonymous-safe**: every one of the three endpoints serves
data that is, by design, public (or nothing, once the visibility filter
hides an account). A token opens nothing that is closed without one; it
selects the limit a request counts towards. Nothing in this module is ever authorized by
gateway-supplied headers. `X-Consumer-Username` / `X-Anonymous-Consumer`
(read only when `hiscore.trust_gateway_headers: true`) select **a log line
and a rate-limit bucket** — never a permission, never a data scope. The
consumer name, whether the caller was anonymous, and its resolved client
IP are attached to the two diagnostically useful log lines: the
rate-limit rejection and the internal-error path. There is deliberately
no per-request access log at `info` level — the request already gets a
line from the shared HTTP server layer, and this endpoint is meant to be
cacheable and high-volume.

Two caveats surfaced during review, both about the rate limiter rather
than data exposure:

!!! warning "`trust_gateway_headers` without a real gateway in front"
    If this is enabled but the module is directly reachable (no Kong, or a
    misconfigured one, actually setting these headers), any caller can set
    its own `X-Consumer-Username` on each request and mint a fresh
    rate-limit bucket every time — silently defeating the in-process
    backstop limiter. No data or access is put at risk (nothing is
    authorized by the header), but the limiter simply stops limiting, with
    no error or signal that it happened. **Leave `trust_gateway_headers`
    false unless a gateway genuinely fronts this module** and strips/sets
    those headers itself.

!!! warning "`limit_by: ip` depends on Kong's own client-IP resolution"
    The anonymous per-IP rate tier (`hiscoreGateway.rateLimit.anonymousPerMinute`,
    wired to Kong's `rate-limiting` plugin with `limit_by: ip`) only gives
    each real caller its own bucket if Kong itself is configured to trust
    the correct upstream hop for the client IP — Kong's own
    `real_ip_header` / `trusted_ips` settings, which are nginx-level Kong
    configuration the chart does not and cannot set, since it only renders
    Kong CRDs, not Kong's proxy configuration. Deployed behind another
    load balancer or CDN without that configured correctly, Kong may see
    every anonymous caller as the same upstream address, collapsing them
    onto one shared bucket. **This is a different setting from goscape's
    own `trust_gateway_headers` above — fixing one does not fix the
    other.**
