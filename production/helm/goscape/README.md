# goscape Helm chart

Helm chart for the [goscape](https://github.com/zsrv/goscape) game server.
Installed **once per role**, selected by `deploymentMode`.

## Prerequisites

- Kubernetes + Helm v3.
- A goscape image with the packed game cache baked in at
  `/usr/share/goscape/pack`. Build it with the repo's `cmd/goscape/Dockerfile`
  after placing the source content at `data/src` (see repo `make pack`). The
  pack step verifies the content against the checksums pinned for the
  reference Content tree, as Engine-TS does; for any other content build with
  `PACK_FLAGS=--verify=false`.

## Deployment modes

| `deploymentMode` | Workload | Modules | State |
|---|---|---|---|
| `SingleBinary` | StatefulSet | ondemand + world + login + friends + hiscore | PVC |
| `Management` | StatefulSet | login + friends + hiscore | PVC |
| `World` | Deployment | ondemand + world (dials Management) | none |

The `account` module (player portal + AccountService gRPC) rides on the two
stateful modes and is off by default — see [Account portal](#account-portal).

## Install

Single binary (everything in one pod):

```bash
helm install goscape ./production/helm/goscape -f production/helm/goscape/single-binary-values.yaml
```

Central management + multiple worlds:

```bash
helm install goscape-mgmt ./production/helm/goscape -f production/helm/goscape/management-values.yaml

helm install goscape-world-1 ./production/helm/goscape -f production/helm/goscape/world-values.yaml \
  --set goscape.node.id=1 \
  --set goscape.loginServerAddress=goscape-mgmt:2004 \
  --set goscape.friendsServerAddress=goscape-mgmt:2005

helm install goscape-world-2 ./production/helm/goscape -f production/helm/goscape/world-values.yaml \
  --set goscape.node.id=2 \
  --set goscape.loginServerAddress=goscape-mgmt:2004 \
  --set goscape.friendsServerAddress=goscape-mgmt:2005
```

The Management release's NOTES prints the exact `loginServerAddress` /
`friendsServerAddress` to use.

## Configuration

Common values live under `goscape.*` (rendered into goscape's `config.yaml`).
Any setting without a dedicated key can be set via `goscape.extraConfig`, which
is deep-merged over the generated config. Workload knobs (resources, scheduling,
security contexts, `extraEnv`/`extraArgs`) live under the per-mode section
(`singleBinary` / `management` / `world`).

> **`extraConfig` keys must match goscape's config schema exactly.** goscape loads its config with strict unmarshalling — any unknown key under `goscape.extraConfig` will cause the pod to fail at startup.

### Custom login RSA key

By default the world server decrypts RuneScape login packets with a built-in RSA key. To use your own (World / SingleBinary modes), pre-create a Secret holding the PEM-encoded private key and reference it via `goscape.loginRsaKey.existingSecret`:

```bash
goscape-cli rsa gen --bits 1024 --out-dir ./keys
kubectl create secret generic goscape-login-rsa --from-file=private.pem=./keys/private.pem
helm upgrade --install <release> ./goscape \
  --set goscape.loginRsaKey.existingSecret=goscape-login-rsa
```

The Secret is mounted read-only at `/etc/goscape-login-rsa` and wired into `world.rsa_private_key_path`. The matching public key must be baked into the Java client (`Client.java` `LOGIN_RSAN` / `LOGIN_RSAE`), or every login fails. Leave `existingSecret` empty to keep the built-in key.

### Shared secret between the services

The world calls the login and friends servers over gRPC, and by default those ports accept any caller that can reach them — including RPCs that ban, mute and kick players. Give the services a shared secret and they refuse every call that does not carry it:

```bash
kubectl create secret generic goscape-internal --from-literal=token="$(openssl rand -hex 32)"
helm upgrade --install <release> ./goscape \
  --set goscape.internalGrpc.existingSecret=goscape-internal
```

The Secret's `token` key (rename it with `goscape.internalGrpc.secretKey`) becomes `internal_grpc.token` in every pod of the release. **Every release that talks to another must be given the same value**: set it on the Management release and on each World release, and copy the Secret into each namespace they run in. A World release without it, or with a different value, is refused by the Management release, and its players are told the login server is offline. The pod does not start if the Secret or the key is missing.

Roll it out in one step. A release that has the token refuses callers that do not, so upgrading the Management release first locks the World releases out until they are upgraded too; plan a short maintenance window, or upgrade them together.

The token is sent in clear text inside the cluster. It stops a pod that can merely reach the ports; use `networkPolicy.enabled` (or a mesh) as well.

> **NetworkPolicy is same-namespace.** When `networkPolicy.enabled=true` in Management mode, only goscape pods carrying `app.kubernetes.io/name: goscape` in the **same namespace** may reach the login/friends gRPC ports. Install World releases in the same namespace as the Management release (or adjust the policy). The hiscore HTTP port has its own rule — see `hiscoreGateway` below.

### Account portal

The portal is opt-in, because it is the one module that cannot run on defaults
alone: `publicUrl` has no sensible default and the module refuses to start
without it. Enable it on a `SingleBinary` or `Management` release:

```bash
kubectl create secret generic goscape-account \
  --from-literal=admin-token="$(openssl rand -hex 32)"
helm upgrade --install <release> ./goscape \
  --set goscape.account.enabled=true \
  --set goscape.account.publicUrl=https://portal.example.com \
  --set goscape.account.existingSecret=goscape-account
```

That renders the `account:` config block, adds the portal (8081) and
AccountService (2006) container ports, and publishes the portal on the release's
Service. `accountIngress` is a separate Ingress from the ondemand one, since the
portal is browser-facing on its own hostname — which must match `publicUrl`,
because that value is the base of every emailed verification/reset link and the
OAuth redirect URI.

`existingSecret` names one Secret read for four optional keys: `admin-token`
(guards the admin gRPC surface), `smtp-password`, `discord-client-secret`, and
`two-factor-encryption-key` (32 random bytes, base64, for example
`openssl rand -base64 32`; it encrypts the authenticator secrets of two-factor
login at rest, and once secrets are stored with it, it has to stay).
Only the keys you create are used — an absent key leaves the variable unset,
which expands to the empty string, which is already each field's "feature off"
value. **These values are substituted into `config.yaml` before it is parsed, so
they must be plain scalars**: a value containing `: `, or leading `{`/`[`/`*`/`&`/
`!`/`%`/`@`, will corrupt the file. Random hex or base64url tokens are safe. The
same applies to the PostgreSQL password, which is substituted into the DSN.

**Other software can log people in with their portal account** (a forum, a wiki),
through OpenID Connect. Put the key that signs the logins and each client's
secret into a Secret, and list the clients in the values:

```bash
openssl genrsa -out signing-key.pem 2048
kubectl create secret generic goscape-oidc \
  --from-file=signing-key.pem \
  --from-literal=client-forum="$(openssl rand -hex 32)"
```

```yaml
goscape:
  account:
    oidc:
      existingSecret: goscape-oidc
      clients:
        - id: forum
          name: The Forum
          redirectUris: ["https://forum.example.com/auth/oidc/callback"]
          email: true
```

**Set `goscape.account.trustedProxies` when the portal is behind an Ingress.**
Every connection then reaches the portal from the ingress controller, and the
portal's per-address limits (registrations, logins, mail) would be one bucket
for the whole site. List the controller's pods as CIDRs:

```bash
  --set 'goscape.account.trustedProxies={10.42.0.0/16}'
```

The portal then reads the client address from `X-Forwarded-For`, and only on
connections from those addresses.

`goscape.account.twoFactor.adminRequired=true` closes the portal's admin pages
to an admin account that has not turned two-factor login on. Players can turn it
on for themselves either way.

Settings without a dedicated key — argon2 cost, session TTLs — go in
`goscape.extraConfig` under `account:`.

`goscape.account.gameLogin=true` additionally points game login at the portal:
it sets `login.auth_mode: account`, dials AccountService over loopback, and
turns `login.auto_register` off, which that mode requires (with the portal in
charge, accounts are created there, not on first game login). It is deliberately
a separate switch: running the portal is not the same decision as changing how
every player authenticates. Existing players' saves are unaffected, but the
credentials they log in with change, so plan that switch with a maintenance
window.

The AccountService gRPC port is intentionally **not** on the Service: `login`
reaches it over loopback inside the same pod in both stateful modes, so a
Service port would widen a bearer-token-guarded admin surface with no in-cluster
consumer. Use `kubectl port-forward` when running `goscape-cli account`.

### Game website

`goscape.website.enabled=true` adds the game's website to a `SingleBinary` or
`Management` release: news, hiscores and how many players are online. It has a
host name of its own (`websiteIngress`), beside the portal's:

```yaml
goscape:
  account:
    enabled: true
    publicUrl: https://account.example.com
    cookieDomain: example.com
  website:
    enabled: true
    publicUrl: https://www.example.com
    news:
      2026-12-27-new-world.md: |
        # A new world

        World 2 opened today.
```

The website has no accounts. With the portal in the same release, "Log in" on
the website goes to the portal and comes back, and the website knows who is
logged in. For that the browser has to send it the portal's session cookie,
which is what `goscape.account.cookieDomain` is for: the parent domain of both
host names. **Every site under that domain is sent the cookie**, so all of them
have to be yours. The chart refuses to render the two together without it.

News items are files named after their date and address. They are mounted from
a ConfigMap of their own, and the website reads it again every few seconds: a
new item is on the site about a minute after `helm upgrade`, and the pod, with
the players on it, is not restarted. To keep the news out of your values, name
your own ConfigMap in `goscape.website.existingNewsConfigMap`.

Behind an Ingress set `goscape.website.trustedProxies` as well, for the reason
given above for the portal: otherwise all visitors share one limit on requests.

### Developer portal

`goscape.developer.enabled=true` adds the site on which people register the
software they write for the APIs, to a release that runs the account portal:

```yaml
goscape:
  account:
    enabled: true
    publicUrl: https://account.example.com
    cookieDomain: example.com
  developer:
    enabled: true
    publicUrl: https://developers.example.com
```

It has a host name of its own (`developerIngress`) and shares the portal's login
the way the website does, so `goscape.account.cookieDomain` is needed here too.
Behind an Ingress set `goscape.developer.trustedProxies`.

To let people get access to the hiscores API there, say where software reaches
it:

```yaml
goscape:
  developer:
    apis:
      hiscores:
        url: https://api.example.com   # what comes before /v1
        approval: automatic            # or review
        perMinute: 600
```

The hiscores API runs in every `SingleBinary` and `Management` release.
`hiscoreIngress` puts it on a host name of its own, with any ingress controller.
Set `goscape.hiscore.trustedProxies` with it: otherwise all callers together
have the 120 requests a minute that are meant for one address.
`goscape.hiscore.corsOrigins` names the sites whose scripts may use the API from
a browser, or `*` for all.

`hiscoreGateway` is for those who run Kong and want its keys, limits and cache in
front of this API. It has an Ingress of its own, so it is one or the other.
Behind it an app counts as an anonymous caller, since
it shows its token to goscape and not to Kong. Raise
`hiscoreGateway.rateLimit.anonymousPerMinute` above `perMinute` there, or Kong
stops an app before its own limit does. An address without a token is still held
to `hiscore.backstop_rate` by goscape. A reply from Kong's cache is not counted
in an app's usage.

### Event feed

`goscape.feed.enabled=true` adds the public event feed, which tells other
software which player has reached a new level, as a list and as a live stream.
Every request needs a token, so it takes the developer portal in the same
release, and has to be offered there:

```yaml
goscape:
  feed:
    enabled: true
  developer:
    apis:
      feed:
        url: https://feed.example.com  # what comes before /v1
        approval: review               # or automatic
        perMinute: 60
```

It has a host name of its own (`feedIngress`): its paths begin with `/v1` as
those of the hiscores API do. A stream is an answer that does not end, with
something in it every 15 seconds. That suits a controller that closes silent
connections after a minute, as nginx does; it asks nginx not to hold the answer
back (`X-Accel-Buffering`). A controller with a limit on how long an answer may
take, such as Envoy's `timeout`, needs it switched off for this host. Set
`goscape.feed.trustedProxies`, for the reason given above for the portal: the
limit on unknown tokens is one for each address.

Worlds send what goes into the feed to the login service, which keeps it only
while there is a feed: nothing from before it was switched on is in it.

`goscape.feed.webhooks=true` sends it to the addresses that teams set up in the
developer portal, too. The pod then makes requests to other people's servers,
which is why it is off by default: HTTPS, to port 443 or one from 1024 on, on
the public internet only, and never by a proxy. A NetworkPolicy of your own that
restricts what pods may reach has to let that through; the chart's does not
restrict it.

### Player data API

`goscape.playerdata.enabled=true` adds the API for what is a player's own: the
history of their experience, for software that this player lets see it. It takes
the developer portal in the same release, where the software gets access and
names the addresses that players come back to, and the account portal, which asks
the players:

```yaml
goscape:
  playerdata:
    enabled: true
  developer:
    apis:
      playerdata:
        url: https://players.example.com  # what comes before /v1
        perMinute: 120                    # for all players of an app together
```

An administrator looks at every app that asks for it: that cannot be switched
off. It has a host name of its own (`playerdataIngress`); set
`goscape.playerdata.trustedProxies` with it.

While it is on, the login service keeps what every player gains in each skill,
hour by hour, for 365 days, whether or not they use such software. That is one
row in the central database for each hour and skill in which a player gained
something: about 2,200 in a year for somebody who trains three skills for two
hours a day.

### Security defaults

Pods run as uid `65532` with a read-only root filesystem and all capabilities
dropped; the ServiceAccount token is not mounted (goscape never talks to the
Kubernetes API). The default memory limit is `2Gi` per workload (the world
process fills to its GC ceiling at ~1.1–1.3Gi under load).

### Probes

`admin.enabled` (default `true`) runs goscape's admin listener on
`admin.port` (default `8083`) and probes **every** workload through it:

| Probe | Endpoint | What it proves |
| --- | --- | --- |
| `livenessProbe` | `httpGet /healthz` on `admin` | the process is up. It checks nothing else, on purpose. |
| `readinessProbe` | `httpGet /readyz` on `admin` | no shutdown in progress, every module `Running`, and — where a world runs — its tick loop ticked recently. |

That split is load-bearing: a stalled tick loop or a slow cold-cache boot must
take the pod out of Service endpoints (readiness) and must **not** restart-loop
it (liveness). The timing knobs (`<mode>.livenessProbe.initialDelaySeconds` /
`periodSeconds` / `failureThreshold`) are unchanged.

`/readyz` subsumes the older ondemand-port `httpGet /healthz` readiness probe
and extends the same tick check to **Management**, which previously had nothing
finer than a `tcpSocket` connect. The ondemand `/healthz` route itself is
unchanged and still available.

`admin.pprof` (default `false`) also serves the Go runtime profiler under
`/debug/pprof/` on that port, for finding out where a slow tick or a growing
heap comes from:

```sh
kubectl port-forward pod/<pod> 8083:8083
go tool pprof 'http://127.0.0.1:8083/debug/pprof/profile?seconds=30'   # CPU
go tool pprof http://127.0.0.1:8083/debug/pprof/heap                   # memory
```

Leave it off when you are not using it: a heap profile shows what the process
holds in memory. The command line is never served.

The admin port is a named `containerPort` only. It is deliberately absent from
every Service, Ingress and Kong route, because `/readyz` reports the module
names this pod runs and the state of each. It is likewise absent from the
NetworkPolicy, and that is correct rather than an omission: kubelet probes
originate on the node the pod runs on, and Kubernetes documents that ingress
policy never applies to them — "traffic to and from the node where a Pod is
running is always allowed, regardless of the IP address of the Pod or the
node", and Pods have no "ability to block access from their resident node"
([NetworkPolicy concepts](https://kubernetes.io/docs/concepts/services-networking/network-policies/)).
So the probes keep working with `networkPolicy.enabled=true` while `/readyz` —
whose body names the modules this pod runs and the state of each — stays
unreachable from every other pod. Opening the port would give that up for
nothing. A CNI that enforces policy on probe traffic anyway is outside what the
docs promise; add a rule via `extraManifests` there.

Set `admin.enabled: false` to bind nothing and fall back to the previous probes
(`tcpSocket` liveness on `world-tcp`/`login-grpc`; `httpGet /healthz` on
`ondemand-http`, or `tcpSocket` on `login-grpc` in Management).

The same readiness verdict is also served over the standard
`grpc.health.v1.Health` service on each gRPC port (login, friends, account) —
usable from `grpc_health_probe` or a service mesh with no extra configuration
and no extra port. It reports whole-process status; the request's `service`
field is ignored.

`goscape.shutdownDelay` (default `0s`) makes the process keep serving for that
long after SIGTERM while both readiness surfaces already report not-ready, so
the pod leaves its Service endpoints before it stops accepting. Keep it
comfortably below the pod's `terminationGracePeriodSeconds`; this chart does not
set that field, so the Kubernetes default of 30s applies unless you add one via
`extraManifests` or a patch.

`--config.expand-env=true` is now always on, so `${VAR}` references inside
`goscape.extraConfig` resolve from the container's environment — set the var
via `<mode>.extraEnv`, using `secretKeyRef` for secrets rather than a literal
value. (The portal's own secrets need none of that; see
[Account portal](#account-portal).)
Because expansion is unconditional, a literal `$` anywhere in `extraConfig`
must be escaped as `$$` per `drone/envsubst` (used to expand the config).

`goscape.node.debug` is the engine's debug mode (one value, rendered into both
`world.node_debug` and `ondemand.node_debug`, which the modules keep separately).
It sends players extra debug information such as missing-trigger messages, and it
is the gate on `/rs2.cgi` serving the Java applet bootstrap for `plugin=1`. The
chart defaults it **off**, unlike the engine, whose `true` default suits
development rather than a public server. Set it `true` if you serve the applet.

`goscape.node.production` is `world.node_production`. The chart defaults it
**on**, unlike the engine: with it off, *every* player who logs in gets staff
level 4, which includes the developer commands. It also switches on the login
rate limits and `::reboot`, and a player whose script fails is logged out.

`image.digest` pins the image by digest (`repo@sha256:...`); when set, `image.tag` is ignored.

`hiscoreGateway.proxyNamespace` / `hiscoreGateway.proxyPodSelector` scope the
NetworkPolicy's hiscore rule to the Kong proxy pods when
`hiscoreGateway.createGatewayConfig` and `networkPolicy.enabled` are both true,
so in-cluster callers cannot bypass Kong's key-auth and rate limiting.

#### Upgrading from a release before these defaults

- **Volume ownership.** Pods previously ran as root, so everything already on an
  existing PVC — the sqlite database, `players/*.sav` — is owned by uid 0. The
  chart now runs as uid `65532` and relies on `fsGroup: 65532` (with
  `fsGroupChangePolicy: OnRootMismatch`, so the relabel happens once rather than
  on every start) to make that data writable again. This works on CSI drivers
  that honour fsGroup. On NFS, or on any driver whose CSIDriver object sets
  `fsGroupPolicy: None`, the kubelet does **not** apply fsGroup: `chown -R
  65532:65532` the volume contents before upgrading, or the world process will
  fail to write saves.
- **`$` in `extraConfig`.** `--config.expand-env=true` is now always on, so a
  literal `$` in `goscape.extraConfig` — most often inside a password or an
  argon2 PHC string — is consumed by the expansion and the value silently
  changes. Escape every literal `$` as `$$` before upgrading.
- **`goscape.node.debug` now defaults to `false`.** Earlier releases inherited
  the engine's `true`, so players received debug information such as
  missing-trigger messages. Two consequences on upgrade: those messages stop
  (the reason for the change), and `/rs2.cgi` stops serving the **Java applet**
  bootstrap for `plugin=1`, since the engine gates the applet template on the
  same flag. If your players use the applet rather than the JS/WebSocket client,
  set `goscape.node.debug=true` before upgrading.
- **`goscape.node.production` now defaults to `true`.** Earlier releases left
  `world.node_production` at the engine's `false`, which gave every player staff
  level 4. After the upgrade a character has the staff level stored for it, so
  give your staff theirs first (`account.staff_mod_level` in the central
  database). The login rate limits come on with it: 30 logins a minute from one
  address, 5 in 15 seconds from one device. If your load balancer hides the
  players' addresses (`externalTrafficPolicy: Cluster`), all players share one:
  keep the addresses (`externalTrafficPolicy: Local`), or set
  `world.node_ratelimit_address_login: 0` in `goscape.extraConfig`.
- **`world.content_watch`.** It writes a stamp file into `cache_path`, which is
  incompatible with the `readOnlyRootFilesystem: true` container default (and
  with a read-only cache mount). Leave it off in Kubernetes, or mount the cache
  path writable.

## Testing

Run the in-cluster connectivity test against a deployed release (requires a live cluster):

```bash
helm test <release>
```

For a cluster-free render/lint smoke check of all three example values files, use `make helm-test` and `make helm-lint` from the repo root. `make helm-test` also runs `helm-test-account`, `helm-test-website`, `helm-test-developer` and one target for each API, which render the variants with them and assert that each of their guard rails fires.
