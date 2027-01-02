# Deployment scenarios

goscape ships as a single binary that can run the whole server or just one part of it. That flexibility means there is no single "correct" way to deploy it — the right layout depends on how many players you serve and how you want to scale. This page walks through five concrete layouts, from a one-process development server to a Kubernetes fleet, and points at the exact configuration each one needs.

Two choices shape every layout:

- **Which modules run where.** The `target` key selects a set of modules, and each module's own `enable` key gates it; a module runs only when both include it. The [Administrator's Guide overview](<https://goscape.github.io/goscape/rev-245.2/admin/index.md#modules-and-the-target-flag>) explains the modules, the [dependency graph](<https://goscape.github.io/goscape/rev-245.2/admin/index.md#module-dependency-graph>), and the [network listeners](<https://goscape.github.io/goscape/rev-245.2/admin/index.md#network-surfaces-and-ports>) they expose.
- **Which database backend the central database uses.** `login`, `friends`, `account`, `hiscore`, `feed`, `playerdata`, `website` and `developer` are the modules that use the central database (`website` only reads it, and `account`, `feed`, `playerdata`, `website` and `developer` run only when you enable them); `sqlite` keeps it in a local file, while `postgres` makes it a network service. See [Configuration](<https://goscape.github.io/goscape/rev-245.2/admin/configuration/index.md#choosing-a-database-backend>) for the `database:` section.

Throughout this page the ports `8080` (OnDemand HTTP), `43594` (world TCP), `2004` (login gRPC), `2005` (friends gRPC), and `8082` (hiscores HTTP) are the values from the overview's [listener table](<https://goscape.github.io/goscape/rev-245.2/admin/index.md#network-surfaces-and-ports>); every port and bind address is configurable through the [Config reference](<https://goscape.github.io/goscape/rev-245.2/admin/config-reference/index.md>).

## Before you let other people in

The defaults suit a server on your own machine. Three of them have to change before a world is open to others, whatever the layout:

- **`world.node_production: true`.** While it is `false`, the default and upstream's, **every player who logs in gets staff level 4**: they can give themselves items, move anywhere and use every developer command. With `true` a character has the staff level stored for it (`account.staff_mod_level` in the central database, `0` for a new one). It also turns on the login rate limits and `::reboot`, and logs a player out whose script fails. A world that listens on more than the loopback address with it off says so in a warning at startup. The Helm chart sets it to `true`.
- **Your own login RSA key.** The built-in one is public; see [Login RSA keys](<https://goscape.github.io/goscape/rev-245.2/admin/operations/index.md#login-rsa-keys>).
- **The gRPC ports stay private**: `2004`, `2005` and `2006`. If they have to leave the host, set `internal_grpc.token` ([scenario 3](<#3-multi-host-central-management-plus-world-hosts>)).

## 1\. Single binary with SQLite (development and small deployments)

The simplest layout is one process that runs everything. Set `target: all` and the process starts every module you have enabled; with the default `sqlite` backend it keeps its state in a local database file and needs no external services at all. This is what the bundled example preset does, and it is the layout the [Quick start](<https://goscape.github.io/goscape/rev-245.2/admin/quickstart/index.md>) walks through step by step.

Inside that single process the world module still reaches login and friends over gRPC, but those calls stay on the loopback interface (`127.0.0.1:2004` and `127.0.0.1:2005` by default) — no network hop leaves the host.

```
graph LR
    client([Game client])
    subgraph host["Single host — one goscape process (target: all)"]
        direction LR
        ondemand["ondemand<br/>HTTP :8080"]
        world["world<br/>TCP :43594"]
        login["login<br/>gRPC :2004"]
        friends["friends<br/>gRPC :2005"]
        hiscore["hiscore<br/>HTTP :8082"]
        db[("SQLite file<br/>data/goscape.db")]
        world -->|loopback gRPC| login
        world -->|loopback gRPC| friends
        login -->|reads / writes| db
        friends -->|reads / writes| db
        hiscore -->|reads| db
    end
    client -->|game cache over HTTP| ondemand
    client -->|gameplay over TCP| world
```

*Figure 1: one process runs every enabled module; the login/friends gRPC calls never leave the host, login and friends write to a single SQLite file, and hiscore serves reads from it.*

> [!TIP]
>
> **When this layout is enough**
>
> A single-binary SQLite server is ideal for development, testing, and small single-world deployments. Because everything shares one process and one file, it has the fewest moving parts to operate. Move to one of the layouts below only when you need to scale a part of the server independently or spread it across hosts.

## 2\. Split targets on one host

You can run each module as its own process on the same machine — for example one process with `target: login`, one with `target: friends`, one with `target: world`, and one with `target: ondemand`. Each process enables only the module it should run (a target pulls its dependencies into the process, but a dependency stays dormant unless its own `enable` is `true`). This lets you restart, resource-limit, or log each part independently without splitting across hosts yet.

The processes coordinate through two channels. The world process **dials** the login and friends processes over gRPC, so its config must point at them:

```yaml
world:
  login_server_enabled: true
  login_server_address: 127.0.0.1:2004     # --world.login-server-address
  friends_server_enabled: true             # default is false — set it to use friends
  friends_server_address: 127.0.0.1:2005   # --world.friends-server-address
```

The login and friends processes **share state** through the central database, and so does every other module that uses it: `account`, `hiscore`, `feed`, `playerdata`, `website` and `developer`. Each opens it for itself. The `world` and `ondemand` processes never do.

> [!WARNING]
>
> **SQLite serializes writers; PostgreSQL is the safe multi-process choice**
>
> With the `sqlite` backend these processes must share a filesystem (hence the same host), and a local one, because all open the same file. goscape opens SQLite in write-ahead-logging mode (`PRAGMA journal_mode=WAL`) with a five-second busy timeout (`busy_timeout(5000)`) and a single connection per process, so two processes writing one file **work**, but SQLite still allows only one writer at a time across the whole file: under write contention the second process waits up to the busy timeout and can then fail with a "database is locked" error. Each process also runs its own schema migrator at boot, serialized by the same timeout.
>
> Switch the backend to `postgres` once you split them into separate processes. PostgreSQL is built for concurrent clients, removes the single-writer serialization, and is the only option once those modules move onto different hosts (the next scenario).
>
> A query that takes longer than `database.postgres.query_timeout` (30 seconds) is given up. That is a setting of the connection, which a pooler such as PgBouncer may refuse: set it to `0` there. See [Configuration](<https://goscape.github.io/goscape/rev-245.2/admin/configuration/index.md#choosing-a-database-backend>).

```
graph LR
    client([Game client])
    subgraph host["Single host — four goscape processes"]
        direction LR
        ondemand["target: ondemand<br/>HTTP :8080"]
        world["target: world<br/>TCP :43594"]
        login["target: login<br/>gRPC :2004"]
        friends["target: friends<br/>gRPC :2005"]
        db[("Central database<br/>(shared SQLite file<br/>or PostgreSQL)")]
        world -->|gRPC :2004| login
        world -->|gRPC :2005| friends
        login -->|writer| db
        friends -->|writer| db
    end
    client -->|HTTP| ondemand
    client -->|TCP| world
```

*Figure 2: four processes on one host; the world process dials login and friends over gRPC, and only login and friends touch the central database, as would the other modules that use it.*

## 3\. Multi-host: central management plus world hosts

To scale past a single machine, split the server into a **central management host** that runs `login` + `friends` against a PostgreSQL database, and **one or more world hosts** that each run `world` + `ondemand` and dial the management host's gRPC endpoints. This is the layout PostgreSQL exists for: the SQLite backend cannot span hosts, so `postgres` is **required** here.

On the management host, choose the PostgreSQL backend and bind the login and friends listeners to a routable address (the defaults bind `127.0.0.1`, which no other host can reach):

```yaml
database:
  backend: postgres
  postgres:
    dsn: postgres://user:pass@db-host:5432/goscape?sslmode=disable
login:
  enable: true
  grpc_listen_address: 0.0.0.0   # reachable by the world hosts
friends:
  enable: true
  grpc_listen_address: 0.0.0.0
```

On each world host, disable the local login/friends modules and point the world module at the management host with these keys:

```yaml
world:
  enable: true
  login_server_enabled: true
  login_server_address: mgmt-host:2004      # --world.login-server-address
  friends_server_enabled: true
  friends_server_address: mgmt-host:2005    # --world.friends-server-address
```

```
graph LR
    subgraph mgmt["Management host"]
        direction TB
        login["login<br/>gRPC :2004"]
        friends["friends<br/>gRPC :2005"]
        pg[("PostgreSQL")]
        login -->|reads / writes| pg
        friends -->|reads / writes| pg
    end
    subgraph w1["World host 1"]
        w1world["world<br/>TCP :43594"]
        w1od["ondemand<br/>HTTP :8080"]
    end
    subgraph wN["World host N"]
        wNworld["world<br/>TCP :43594"]
        wNod["ondemand<br/>HTTP :8080"]
    end
    w1world -->|login_server_address<br/>gRPC :2004| login
    w1world -->|friends_server_address<br/>gRPC :2005| friends
    wNworld -->|gRPC :2004| login
    wNworld -->|gRPC :2005| friends
```

*Figure 3: N world hosts dial one management host's login and friends gRPC endpoints; login and friends share one PostgreSQL database.*

> [!WARNING]
>
> **Give the services a shared secret**
>
> In this layout the login and friends servers listen on an address other hosts can reach, and by default they answer **any** caller that can connect: one that can reach the login port can ask it to log a player in, save over a player or ban one, and one that can reach the friends port can send messages as any player. Set the same secret on every host:
>
> ```yaml
> internal_grpc:
>   token: "${GOSCAPE_INTERNAL_GRPC_TOKEN}"   # with --config.expand-env
> ```
>
> With it set, login and friends refuse a caller that does not present it and each world presents it on every call. Generate it with something like `openssl rand -hex 32`, give every process the same value, and change it by restarting all of them together — a process holding the old value is refused by one holding the new. The secret proves the caller is one of yours; it does not encrypt the connection, so keep these ports on a private network as well. Empty (the default) keeps the old behaviour: no check.

> [!WARNING]
>
> **One login service, and one of each world**
>
> What a character owns is in a file that the login service keeps and nobody else reads. So there is **one login service for a set of characters**, and never a second one for the same `login.save_path`. Each world has a number of its own (`world.node_id`): two with the same one log each other's players out, and the one that is left last writes over the saves of the other. More room for players is another world, not another copy of one.

> [!NOTE]
>
> **Match the friends profile to the world profile**
>
> The friends server serves a single `profile` and rejects a world whose profile does not match. Keep the world module's `node_profile` (default `main`) and the friends module's `profile` (default `main`) in agreement across every host, or the world's connection to the friends server is refused.

## 4\. Kubernetes with the Helm chart

goscape has a [Helm chart](<https://github.com/goscape/helm-charts>) that packages these layouts for Kubernetes, one for all game revisions:

```bash
helm repo add goscape https://goscape.github.io/helm-charts
helm install goscape goscape/goscape --set image.tag=rev291
```

You install it **once per role**, choosing the role with `deploymentMode`:

| `deploymentMode` | Workload | Modules | State |
| --- | --- | --- | --- |
| `SingleBinary` | StatefulSet | ondemand + world + login + friends + hiscore | PVC |
| `Management` | StatefulSet | login + friends + hiscore | PVC |
| `World` | Deployment | ondemand + world (dials Management) | none |

The `account`, `feed`, `playerdata`, `website` and `developer` modules ride on the two stateful modes but are off unless you turn them on — see the bullets below. The game's client for the browser is a small pod of its own beside a `SingleBinary` or `World` release, and off by default too.

The chart renders `world.node_production: true` (`goscape.node.production`), unlike the server's own default; set it to `false` only for a development cluster ([why](<#before-you-let-other-people-in>)).

`SingleBinary` maps to scenario 1 and `Management` + `World` map to scenario 3: a single `Management` release (a StatefulSet with a PersistentVolumeClaim for the saves and its database) is dialed by any number of `World` releases. Install one `World` release per world with a distinct release name and `goscape.node.id`, the number of the world as players see it, pointing each at the management Service. **More worlds are more releases, not more replicas**: a release has one server pod, for the [reason above](<#3-multi-host-central-management-plus-world-hosts>), and the chart refuses a second one.

```bash
helm install goscape-mgmt goscape/goscape --set image.tag=rev291 \
  --set deploymentMode=Management

helm install goscape-world-1 goscape/goscape --set image.tag=rev291 \
  --set deploymentMode=World \
  --set goscape.node.id=1 \
  --set goscape.loginServerAddress=goscape-mgmt:2004 \
  --set goscape.friendsServerAddress=goscape-mgmt:2005
```

`helm show values goscape/goscape` prints every value with what it does, and [the chart's README](<https://github.com/goscape/helm-charts/tree/main/charts/goscape>) goes through them. A few points matter to operators:

- **The image tag is the game revision.** `rev291` is the newest release of revision 291, `rev274` that of 274, and `rev291-v…` a certain release. Without a tag the chart installs the newest revision. The images have the packed game cache in them, so the pods have no volume for it; see [scenario 5](<#5-container-images>).
- **`goscape.extraConfig` is an escape hatch, deep-merged over the generated config.** Any setting without a dedicated chart value can be set under `goscape.extraConfig`, which is merged on top of the config the chart generates.

  > **`extraConfig` keys must match the config schema exactly**
  >
  > goscape decodes its config strictly, so an unknown key under `goscape.extraConfig` — a typo or a stale key — makes the pod fail at startup rather than warn. See [Configuration](<https://goscape.github.io/goscape/rev-245.2/admin/configuration/index.md#strict-decoding>) for how strict decoding behaves and how to catch a bad key before you deploy.
- **NetworkPolicy is same-namespace.** With `networkPolicy.enabled=true` in `Management` mode, only goscape pods carrying the `app.kubernetes.io/name: goscape` label **in the same namespace** may reach the login and friends gRPC ports. Install `World` releases in the same namespace as the `Management` release, or widen the policy yourself.
- **A mistyped value is an error**, and is not ignored: the chart knows all of its values.
- **Put the saves on a volume you can trust.** `persistence.storageClass` and `.size` say which; the volume is kept when the release is uninstalled, unless you set `persistence.retentionPolicy`, and `persistence.existingClaim` takes one of your own. How to back it up is in [the chart's README](<https://github.com/goscape/helm-charts/tree/main/charts/goscape#backup-and-restore>).
- **Metrics, traces and records** are `goscape.telemetry` and `goscape.packetCapture`, off by default; see [Metrics](<https://goscape.github.io/goscape/rev-245.2/admin/operations/index.md#metrics>).
- **The account portal is opt-in.** It is the one module the chart cannot switch on for you: `goscape.account.publicUrl` has no sensible default and the module refuses to start without it. Set `goscape.account.enabled=true` with that URL on a `SingleBinary` or `Management` release, and the chart renders the portal's config, its two container ports, and a Service entry for the portal. The portal's secrets come from one Secret named by `goscape.account.existingSecret`, read for the optional keys `admin-token`, `smtp-password` and `discord-client-secret`; a key you do not create simply leaves that feature off. Its [route](<#publishing-the-sites-and-apis>) is on the host name of `publicUrl`, since that URL is the base of every emailed link and the OAuth redirect. Switching game login over to portal passwords is a separate flag, `goscape.account.gameLogin` — a change to how every player authenticates, so the chart never implies it from the portal being on. Letting a forum or a wiki log people in with the same account is `goscape.account.oidc`, with a Secret of its own; see [Logging in to other software](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>). Software for your staff gets its key and its way in by `goscape.account.staffService`; see [Software for your staff](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#software-for-your-staff>). [The admin portal](<https://goscape.github.io/goscape/rev-245.2/admin/admin-portal/index.md>) needs both.
- **People can play in their browser.** Set `client.enabled=true` and `client.publicUrl` on a `SingleBinary` or `World` release. The chart takes the client of the server's revision, and the website's "Play now" leads to it. Each `World` release has a client of its own, for its own world, on a host name of its own. The published client knows the built-in login key alone, so with a key of your own build one and name it in `client.image`.
- **The game's website is opt-in too.** Set `goscape.website.enabled=true` with `goscape.website.publicUrl` on a `SingleBinary` or `Management` release; it has a host name of its own. With the portal in the same release the two share the login, and the chart then asks for `goscape.account.cookieDomain`, the domain both host names are under. News items go in `goscape.website.news` (file name to Markdown) or in a ConfigMap of your own named by `goscape.website.existingNewsConfigMap`; changing them does not restart the pod. See [The game's website](<https://goscape.github.io/goscape/rev-245.2/admin/website/index.md>).
- **So is the developer portal.** Set `goscape.developer.enabled=true` with `goscape.developer.publicUrl` on a release that runs the account portal, which it needs, and `goscape.account.cookieDomain` as for the website. `goscape.developer.apis.hiscores.url` offers the hiscores API there. See [The developer portal](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md>).
- **So is the event feed.** Set `goscape.feed.enabled=true` on a release that runs the developer portal, and `goscape.developer.apis.feed.url` to offer it there. `goscape.feed.webhooks=true` sends it to other people's servers, too, for which the pod needs [a way to the internet](<https://goscape.github.io/goscape/rev-245.2/admin/event-feed/index.md#where-requests-go>). The chart's NetworkPolicy does not restrict that. See [The event feed](<https://goscape.github.io/goscape/rev-245.2/admin/event-feed/index.md>).
- **So is the player data API.** Set `goscape.playerdata.enabled=true` on a release that runs the developer portal, and `goscape.developer.apis.playerdata.url` to offer it there. From then on every player's history is kept: see [Player data](<https://goscape.github.io/goscape/rev-245.2/admin/player-data/index.md#what-is-kept-and-about-whom>).
- **The hiscores API runs in every `SingleBinary` and `Management` release**. Its route takes the host name of `goscape.developer.apis.hiscores.url`, or the one you give it. See [Hiscores API](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md>).
- **A custom login RSA key is a mounted Secret.** In `World` and `SingleBinary` modes you can replace the built-in login-decryption key: pre-create a Secret holding the PEM-encoded private key and reference it with `goscape.loginRsaKey.existingSecret`. The chart mounts it read-only at `/etc/goscape-login-rsa` and wires it into `world.rsa_private_key_path`. The Java client must carry the matching public key or every login fails, and so must the one for the browser; leave `existingSecret` empty to keep the built-in key.
- **The shared secret between releases is a referenced Secret.** A `World` release dials the login and friends servers of a `Management` release, and those answer any caller unless they share a secret (see the warning in the multi-host section above). Create one Secret with a `token` key, name it in `goscape.internalGrpc.existingSecret` on **every** release, and roll the releases out together; the chart passes it to the server as `internal_grpc.token`. It is worth setting on a `SingleBinary` release too, where the services talk over the loopback address inside one pod.

For PostgreSQL, set `goscape.database.backend=postgres` (in `Management` or `SingleBinary` mode) and supply the password through a referenced Secret rather than in the values file. goscape can log in with a certificate instead, and check the server's: `goscape.database.postgres.tls`.

> [!WARNING]
>
> **SQLite does not belong on network storage**
>
> Without that setting the database is a SQLite file on the release's volume, and SQLite does not support the way goscape uses it on a network filesystem such as NFS. If your cluster has no other volumes, use PostgreSQL. The players' saves are plain files and may stay there, with two things to look at. goscape's pods run as user `65532`, and the kubelet does not change the owner of what is on NFS: `chown` the export to it, or the login service cannot write a save. And mount it `hard`, the default, so that an NFS server that is away for a moment is waited for.

```
graph LR
    subgraph ns["One Kubernetes namespace"]
        direction LR
        subgraph mgmtset["Management release (StatefulSet + PVC)"]
            mlogin["login<br/>:2004"]
            mfriends["friends<br/>:2005"]
        end
        pg[("PostgreSQL")]
        mlogin --> pg
        mfriends --> pg
        subgraph worldset["One World release for each world (Deployment, one pod)"]
            wworld["world :43594"]
            wod["ondemand :8080"]
        end
        wworld -->|goscape-mgmt:2004| mlogin
        wworld -->|goscape-mgmt:2005| mfriends
    end
```

*Figure 4: the Helm chart's Management-plus-World topology in one namespace; the stateful Management release is dialed by one World release for each world.*

### Publishing the sites and APIs

What browsers and other people's software reach goes through a **Gateway**, an object of the [Kubernetes Gateway API](<https://gateway-api.sigs.k8s.io/>). The cluster brings it: it is where TLS ends, and all of the cluster shares it. The chart brings a route to it for each site and API that you switch on.

You need three things in the cluster: the Gateway API's own objects (version 1.2 or newer, the standard channel), software that serves them, and a Gateway that takes routes from goscape's namespace. The routes are plain ones that any such software has; we have tried them with Traefik, whose `kubernetesGateway` provider you have to switch on, and with Envoy Gateway. The chart's README has a Gateway to start from.

```yaml
gateway:
  parentRefs:
    - name: public
      namespace: gateways
      sectionName: https
  trustedProxies: ["10.42.0.0/16"]    # the network of the gateway's pods
  routes:
    client:                           # the client's page, and playing in a browser
      enabled: true                   # on the host name of client.publicUrl
    account:
      enabled: true                   # on the host name of goscape.account.publicUrl
    website:
      enabled: true
    hiscore:
      enabled: true                   # goscape.developer.apis.hiscores.url
```

`developer`, `feed` and `playerdata` are others, and `ondemand` has the game's files and the game itself for a browser client that you run elsewhere. A route is on the host name of the address that the module has already; `hostnames` is for another one, and for those that have none.

> [!WARNING]
>
> **Set `gateway.trustedProxies`**
>
> Every request comes from the gateway, so without this all visitors have one address: they share the limits meant for one, and an address ban is for everybody who plays in a browser. The gateway has to see the visitors' addresses itself for it to work: give its own Service `externalTrafficPolicy: Local`, or whatever your load balancer has for that. The Settings page of the account portal lists your logins with their addresses: look there whether yours is right.

**The game's own port has to stay off the gateway.** It is not HTTP, and the server goes by each player's address, for address bans, login limits and the places people log in from. `gameService.enabled=true` adds a LoadBalancer Service for that port alone, which keeps the addresses. Do not make the release's other Service a LoadBalancer: it has all the ports, without TLS.

In a cluster with an ingress controller and no Gateway, write an Ingress of your own to the release's Service, for example in `extraManifests`, and set `gateway.trustedProxies` to the network of the controller's pods. If the controller limits how long an answer may take, switch that off for the [event feed](<https://goscape.github.io/goscape/rev-245.2/admin/event-feed/index.md#behind-a-reverse-proxy>).

## 5\. Container images

Every release of goscape is also an image, for `linux/amd64` and `linux/arm64`:

```bash
docker pull ghcr.io/goscape/goscape:rev291
```

`rev291` is the newest release of revision 291, and every other revision has one like it. Each release has a tag of its own as well, `rev291-v…`, which never changes. In the image are the `goscape` server at `/usr/bin/goscape` (the entrypoint), the `goscape-cli` tool at `/usr/bin/goscape-cli`, and the **packed game cache at `/usr/share/goscape/pack`**, and nothing else: there is no shell in it. It runs as user `65532` and needs a config file, and somewhere to write if `login` runs in it:

```bash
docker run -d --name goscape -p 8080:8080 -p 43594:43594 \
  -v "$PWD/goscape.yaml:/etc/goscape/goscape.yaml:ro" \
  -v goscape-data:/var/lib/goscape \
  --stop-timeout 90 --restart unless-stopped \
  ghcr.io/goscape/goscape:rev291 --config.file=/etc/goscape/goscape.yaml
```

In that file, `ondemand` and `world` have to listen on `0.0.0.0`, both have `cache_path: /usr/share/goscape/pack`, and what is to be kept (`login.save_path`, a SQLite database) goes under `/var/lib/goscape`. With `admin.listen: 127.0.0.1:8083` the container can have a [health check](<https://goscape.github.io/goscape/rev-245.2/admin/operations/index.md#goscape-health>). For all of it at once on your own machine there is [Docker Compose](<https://goscape.github.io/goscape/rev-245.2/admin/quickstart/index.md#the-short-way-docker>).

Image and [archives](<https://goscape.github.io/goscape/rev-245.2/admin/quickstart/index.md#without-docker-from-a-release>) are signed by GitHub as built by goscape's release workflow from goscape's source. GitHub's command line tool looks whether that is so:

```bash
gh attestation verify oci://ghcr.io/goscape/goscape:rev291 --repo goscape/goscape
gh attestation verify goscape-rev291-v1.0.0-linux-amd64.tar.gz --repo goscape/goscape
```

The image comes with a list of what is in it (an SBOM), and each archive has one as `sbom.spdx.json`. The licences of all of it are in `/usr/share/doc/goscape` in the image, and in `THIRD_PARTY_NOTICES` in an archive.

To build the image yourself, for example with content of your own, in a checkout of the revision's branch:

```bash
make content                  # the revision's game files, into data/src
make goscape-image            # OCI=docker for docker; it is podman otherwise
make image-check              # starts it and sees that it serves the game
```

The build checks the files in `data/src` against those that the revision is made for. For any others, add `PACK_FLAGS=--verify=false`. `make goscape-cli-image` builds a small image with only the `goscape-cli` tool in it.

```
graph LR
    src["Checkout of the revision<br/>+ content at data/src"]
    src -->|cmd/goscape/Dockerfile| img1["goscape image<br/>goscape + goscape-cli<br/>cache at /usr/share/goscape/pack"]
    src -->|cmd/goscape-cli/Dockerfile| img2["goscape-cli image"]
```

*Figure 5: the server image has the game cache in it; the other is for tooling only.*
