# Configuration reference

Every option at its default, as shipped on `rev-225`.

```yaml
# examples/full-config-reference.yaml
# =============================================================================
# goscape — FULL CONFIGURATION REFERENCE
# =============================================================================
# This file documents EVERY configuration key the server understands, each set
# to its built-in default. It is a reference, not a starter config: copy only
# the keys you want to override into your own file. For a minimal working
# preset, see examples/bundled/goscape.yaml.
#
# This file is itself a valid config. Verify it without starting the server:
#   go run ./cmd/goscape --config.file examples/full-config-reference.yaml --config.verify
#
# -----------------------------------------------------------------------------
# How configuration is resolved (lowest to highest precedence):
#   1. built-in defaults (the values shown below)
#   2. this config file            (--config.file <path>)
#   3. CLI flags                   (e.g. --world.tcp-listen-port 43594)
# Environment variables count only where this file names them (see below).
#
# Strictness: the loader uses strict YAML decoding. An UNKNOWN key is a fatal
# boot error, not a warning — keep keys exactly as spelled here.
#
# Flags about this run, which have no key here:
#   --config.file=<path>   config file to load
#   --config.verify        validate the config and exit (no server start)
#   --config.expand-env    replace ${VAR} in this file with the environment
#                          variable VAR before it is read. Only with the
#                          braces: $VAR stays as it is. With a default:
#                          dsn: ${GOSCAPE_DB:-data/goscape.db}
#   --health               ask the server that runs with this config, at
#                          admin.listen, whether it is ready; exit 0 if so
#   --version              print the version and exit
#
# NOTE: every value below is the built-in DEFAULT, with one exception — the
# `enable:` keys of ondemand, world, login and friends are set to `true` so this
# file is a coherent "run the game server" config (the code default for each is
# `false`). The extension modules, `account`, `hiscore`, `feed`,
# `playerdata`, `website` and `developer`, are left at their code default of
# `false`: none is needed to run the game, and `account`, `website` and
# `developer` need a `public_url` before they will validate.
# The two event-export modules, `telemetry` and `packetcapture`, spell their switch
# `enabled:` rather than `enable:` and are likewise left off. A module runs only
# when BOTH its switch is true AND it is included by the active `target`.
# =============================================================================


# ----------------------------------------------------------------------------
# Global settings (top level)
# ----------------------------------------------------------------------------

# Which module(s) to run. The selected target pulls in its dependencies, and
# each module in that set still runs only if its own `enable:` is true — e.g.
# `target: world` with `login.enable: true` also starts login in-process.
#   ondemand  HTTP OnDemand server (pulls in world)
#   world     TCP game server (pulls in login, friends)
#   login     gRPC login service
#   friends   friends server
#   account   player portal + AccountService gRPC
#   hiscore   read-only hiscores JSON API
#   feed      the public event feed: level-ups as they happen, for other software
#   playerdata  what players let other people's software see of them
#   website   the game's website: news, hiscores, players online
#   developer the developer portal: people register their software
#   all       run everything (default)
# CLI: --target
target: all

# Minimum severity to log. One of: trace | debug | info | warn | error.
# CLI: --log.level   (default: info)
log_level: info

# Log output format. One of: text | json.
# CLI: --log.format   (default: text)
log_format: text

# How the `source` attribute is rendered. One of:
#   relative  module-root-relative path, e.g. modules/world/npc_masks.go:42
#             (stays clickable from the repo root in an IDE) — default
#   short     filename only, e.g. npc_masks.go:42
#   full      the compiler's path: absolute under a plain `go run`, or
#             import-path-rooted under -trimpath builds
# CLI: --log.source   (default: relative)
log_source: relative

# How long to wait between receiving SIGTERM and actually stopping the modules.
# For the whole of this window the process keeps serving players, but /readyz
# answers 503 ("shutting down") and every gRPC server's grpc.health.v1 service
# answers NOT_SERVING — so an orchestrator removes this pod from its Service
# endpoints BEFORE it stops accepting. Pair it with a container
# terminationGracePeriodSeconds comfortably larger than this value plus the
# time the modules themselves need to stop. 0 (the default) stops immediately,
# exactly as before.
# CLI: --shutdown-delay   (default: 0s)
shutdown_delay: 0s


# ----------------------------------------------------------------------------
# admin — supervisor HTTP listener (Kubernetes liveness / readiness probes)
# ----------------------------------------------------------------------------
# A tiny HTTP listener, owned by the process root rather than by any module,
# serving exactly two routes:
#
#   GET /healthz  liveness. Always 200 with the body "ok\n" as soon as the
#                 process is up. It deliberately checks nothing: a process
#                 that is merely not ready must be drained, never
#                 restart-looped.
#   GET /readyz   readiness. 200 with {"status":"ready","modules":{...}}, or
#                 503 with {"status":"not ready","reason":"...","modules":{...}}.
#                 It checks, in order: (1) no shutdown has been requested,
#                 (2) the service manager is built and every module is
#                 Running, (3) the world (when this target runs one) has
#                 completed a recent tick — the same tick-loop check the
#                 ondemand /healthz route uses, except that a world still
#                 inside its 30s boot grace counts as NOT ready here, since a
#                 pod must not receive players before its first tick.
#                 `modules` maps each module in this target to its dskit
#                 state (New/Starting/Running/Stopping/Terminated/Failed).
#
# Why it exists: every goscape module owns its own listener, so a host running
# only `target: login` or `target: friends` serves no HTTP at all and could
# previously be probed no better than with a bare TCP connect. This listener
# gives every target the same probe surface. It is the counterpart of Grafana
# Loki's internal_server.
#
# Kubernetes: livenessProbe -> httpGet /healthz, readinessProbe -> httpGet
# /readyz, both on this port. Bind it INSIDE the pod (":9100" or
# "127.0.0.1:9100") and never expose it through a Service, Ingress or gateway:
# /readyz names the modules this process runs and the state each is in.
#
# gRPC hosts get the same verdict for free: login, friends and account each
# register the standard grpc.health.v1 Health service on their existing gRPC
# port, reporting the health of the WHOLE process (the request's `service`
# field is ignored, as in dskit). grpc_health_probe and service meshes can use
# that with no extra configuration and no extra port.
admin:
  # Address for the admin HTTP listener. Empty (the default) disables it and
  # binds nothing. CLI: --admin.listen
  listen: ""

  # Also serve the Go runtime profiler on this listener, under /debug/pprof/:
  # CPU, heap, goroutine, block and mutex profiles and execution traces. It
  # is what tells you WHERE a slow tick or a growing heap comes from, e.g.
  #
  #   go tool pprof http://127.0.0.1:9100/debug/pprof/profile?seconds=30
  #   go tool pprof http://127.0.0.1:9100/debug/pprof/heap
  #
  # (in Kubernetes: `kubectl port-forward` to the admin port first).
  # Off by default and separate from `listen` on purpose: a heap profile shows
  # what the process holds in memory, and a CPU profile costs the process time
  # for as long as the caller asks. Turn it on only while the listener cannot
  # be reached from outside the pod or host. Needs `listen`; the process
  # refuses to start with pprof on and no listener.
  # CLI: --admin.pprof (default: false)
  pprof: false


# ----------------------------------------------------------------------------
# ondemand — HTTP OnDemand server (serves the client cache + /rs2.cgi bootstrap,
#            optional WebSocket -> world bridge)
# ----------------------------------------------------------------------------
ondemand:
  # Run the ondemand module. Code default: false. (yaml-only; no CLI flag.)
  enable: true

  # --- HTTP listener (inlined dskit server.Config) ---
  # CLI: --ondemand.http-listen-network (default: tcp)
  http_listen_network: tcp
  # CLI: --ondemand.http-listen-address (default: 127.0.0.1)
  http_listen_address: 127.0.0.1
  # CLI: --ondemand.http-listen-port (default: 8080)
  http_listen_port: 8080

  # --- HTTP server timeouts (inlined dskit server.Config) ---
  # CLI: --ondemand.graceful-shutdown-timeout (default: 30s)
  graceful_shutdown_timeout: 30s
  # CLI: --ondemand.http-read-timeout (default: 30s)
  http_server_read_timeout: 30s
  # CLI: --ondemand.http-write-timeout (default: 30s)
  http_server_write_timeout: 30s
  # CLI: --ondemand.http-idle-timeout (default: 120s)
  http_server_idle_timeout: 120s

  # --- Source-IP logging (inlined dskit server.Config) ---
  # CLI: --ondemand.log-source-ips-enabled (default: true)
  log_source_ips_enabled: true
  # Header to read the client IP from. Default mirrors the TS getIp() primary.
  # Setting a custom header REPLACES (not augments) dskit's built-in
  # Forwarded / X-Real-IP / X-Forwarded-For chain. Blank both header and regex
  # to fall back to that chain.
  # CLI: --ondemand.log-source-ips-header (default: cf-connecting-ip)
  log_source_ips_header: cf-connecting-ip
  # Regex whose first capture group is the IP. Default extracts the first
  # comma-separated address (TS .split(',')[0].trim()).
  # CLI: --ondemand.log-source-ips-regex
  log_source_ips_regex: '^\s*([^,]+?)\s*(?:,|$)'
  # Log all matched source IPs instead of only the first.
  # CLI: --ondemand.log-source-ips-full (default: false)
  log_source_ips_full: false

  # --- Static-file + cache serving ---
  # The packed cache: the client's archives, songs, jingles and maps are served
  # over HTTP from its client/ directory. CLI: --ondemand.cache-path (default:
  # ./data/pack)
  cache_path: ./data/pack
  # Directory served as a static-file fallback after named routes miss.
  # CLI: --ondemand.public-dir (default: ./public)
  public_dir: ./public

  # --- /rs2.cgi bootstrap params (mirror the world module's NODE_* values;
  #     keep these in sync with the world module when running both) ---
  # CLI: --ondemand.node-id (default: 10)
  node_id: 10
  # CLI: --ondemand.node-members (default: true)
  node_members: true
  # World TCP port; rs2.cgi emits portoff = node_port - 43594 to the applet.
  # CLI: --ondemand.node-port (default: 43594)
  node_port: 43594
  # Whether rs2.cgi may serve the Java applet template when plugin=1.
  # CLI: --ondemand.node-debug (default: true)
  node_debug: true

  # Serve GET /debug/status (players online, current tick, tick age) on the
  # public ondemand listener. It is unauthenticated, so it doubles as a load /
  # presence oracle for attackers — leave off unless you front it with auth.
  # CLI: --ondemand.debug-status-enabled (default: false)
  debug_status_enabled: false

  # --- WebSocket -> world bridge ---
  websocket:
    # Serve a WS bridge at "/" that forwards binary frames to the world module's
    # TCP connection handler. CLI: --ondemand.websocket-enable (default: true)
    enable: true
    # Explicit Origin allowlist. Empty => allow all (TS default). Non-empty =>
    # the Origin header must exactly match an entry or the upgrade is refused
    # with 401. (yaml-only; no CLI flag.)
    allowed_origins: []
    # Reverse proxies in front of the bridge, as addresses or CIDRs. Players who
    # come through one get the address in its X-Forwarded-For header, for
    # address bans, login limits and the session log. Without this they all have
    # the proxy's. (yaml-only; no CLI flag.)
    trusted_proxies: []
    # Max size of a single inbound WS message, in bytes. A larger message
    # closes the connection.
    # CLI: --ondemand.websocket-max-payload-bytes (default: 1600)
    max_payload_bytes: 1600

  # Inject a per-deployment token cookie into the rs2.cgi client page. When
  # true, pub_pem (below) MUST be set and parse as an RSA public key.
  # CLI: --ondemand.websocket-token-protection (default: false)
  ws_token_protection: false
  # RSA public key (PKIX PEM) used to derive the per-deployment token when
  # ws_token_protection is true. yaml-only; omit unless you enable protection.
  #pub_pem: |
  #  -----BEGIN PUBLIC KEY-----
  #  ...
  #  -----END PUBLIC KEY-----

  # --- Advanced dskit server.Config knobs (inlined; no CLI flag; rarely set) ---
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: debug, info, warn, error.
  # (ondemand inherits the dskit HTTP server layer, which does not support trace.)
  #log_level: info
  # HTTP server read-header timeout (default: 0 = no separate header timeout).
  #http_server_read_header_timeout: 0s
  # Request-header logging / level / exclusions.
  #log_request_headers: false
  #log_request_at_info_level_enabled: false
  #log_request_exclude_headers_list: ""


# ----------------------------------------------------------------------------
# internal_grpc — shared secret between goscape's own services
# ----------------------------------------------------------------------------
# The world calls the login and friends servers over gRPC, and the login server
# calls the account service. Those RPCs ban, mute and kick players, load and
# store saves, and check passwords, and by default the listeners accept any
# caller that can reach them. Set a token and they refuse every call that does
# not carry it; only the gRPC health service stays open, for probes.
#
# Give EVERY goscape process the same value, whichever modules it runs: a
# process uses it both to check its callers and to call the others. A world
# without it, or with a different one, is refused and its players are told the
# login server is offline.
#
# The token is sent in clear text (these services dial each other without
# TLS). It stops a caller that can merely reach the port, not one that can read
# the traffic between your services: keep the private network as well.
internal_grpc:
  # 32 or more printable characters without spaces (openssl rand -hex 32).
  # Empty = no check, nothing sent. YAML-only (secret); no CLI flag. With
  # --config.expand-env=true: token: ${GOSCAPE_INTERNAL_GRPC_TOKEN}
  token: ""


# ----------------------------------------------------------------------------
# database — central database shared by login + friends + account + hiscore +
#            website + developer
# ----------------------------------------------------------------------------
# Central database shared by the login, friends, account, hiscore, website
# and developer services.
# Each is an independent client of it with its own pool — with the sqlite
# backend they must share a filesystem; postgres lifts that to a network
# database.
database:
  # Backend: sqlite | postgres.
  backend: sqlite
  sqlite:
    # SQLite file path (parent directories are created automatically).
    dsn: data/goscape.db
  postgres:
    # PostgreSQL DSN, e.g. postgres://user:pass@host:5432/goscape?sslmode=disable
    # Required when backend=postgres.
    dsn: ""
    # Max open connections per service pool.
    max_open_conns: 8
    # How long a query may take before it is given up, and how long a server
    # that does not answer is waited for. It is set as the connections'
    # statement_timeout, unless the DSN has one; set 0 (no limit) for a
    # connection pooler that does not know that.
    query_timeout: 30s


# ----------------------------------------------------------------------------
# friends — gRPC friends / private-message server
# ----------------------------------------------------------------------------
friends:
  # Run the friends module. CLI: --friends.enable (code default: false)
  enable: true
  # CLI: --friends.grpc-listen-address (default: 127.0.0.1)
  grpc_listen_address: 127.0.0.1
  # CLI: --friends.grpc-listen-port (default: 2005)
  grpc_listen_port: 2005
  # Per-world player slot cap. CLI: --friends.world-player-limit (default: 2000)
  world_player_limit: 2000
  # The single profile this friends server serves; mismatched WORLD_CONNECTs are
  # rejected. CLI: --friends.profile (default: main)
  profile: main
  # Bounds how long GracefulStop waits for open streams to close before
  # shutdown forces a hard Stop. CLI: --friends.graceful-shutdown-timeout
  # (default: 5s)
  graceful_shutdown_timeout: 5s
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: trace, debug, info, warn, error.
  #log_level: info


# ----------------------------------------------------------------------------
# login — gRPC login service (account store + player saves)
# ----------------------------------------------------------------------------
login:
  # Run the login module. CLI: --login.enable (code default: false)
  enable: true
  # CLI: --login.grpc-listen-address (default: 127.0.0.1)
  grpc_listen_address: 127.0.0.1
  # CLI: --login.grpc-listen-port (default: 2004)
  grpc_listen_port: 2004
  # Player save-file root directory. CLI: --login.save-path (default: data/players)
  save_path: data/players
  # bcrypt work factor for password hashing (valid 4..31).
  # CLI: --login.bcrypt-cost (default: 10)
  bcrypt_cost: 10
  # Create accounts on first login. CLI: --login.auto-register (default: true)
  auto_register: true
  # Upgrade non-members to members on member worlds.
  # CLI: --login.auto-subscribe-members (default: true)
  auto_subscribe_members: true
  # World-hop cooldown after a graceful logout on another world (hop-timer login
  # reject). CLI: --login.node-hop-time (default: 45s)
  node_hop_time: 45s
  # How long the record of a login is kept: when it was, from which address,
  # and the id that the events of the stay go by. 0 keeps it for good; anything
  # else must be at least 24h.
  # CLI: --login.session-retention (default: 4320h, 180 days)
  session_retention: 4320h
  # Credential verification mode. "local" is the TS-faithful path: bcrypt
  # against account.password (with the lowercase quirk), auto_register
  # honored. "account" delegates to the account module's VerifyGameLogin
  # gRPC (character name + portal account password, case-sensitive, no
  # auto-register) — requires account_grpc_address and auto_register: false
  # (auth_mode=account + auto_register=true is a config conflict: accounts
  # are created by the portal, not on first game login).
  # CLI: --login.auth-mode (default: local)
  auth_mode: local
  # AccountService gRPC address (host:port). Required when auth_mode: account.
  # CLI: --login.account-grpc-address (default: "")
  account_grpc_address: ""
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: trace, debug, info, warn, error.
  #log_level: info


# ----------------------------------------------------------------------------
# world — TCP game server (the engine)
# ----------------------------------------------------------------------------
world:
  # Run the world module. (yaml-only; no CLI flag. Code default: false.)
  enable: true

  # --- TCP listener ---
  # CLI: --world.tcp-listen-network (default: tcp)
  tcp_listen_network: tcp
  # CLI: --world.tcp-listen-address (default: 127.0.0.1)
  tcp_listen_address: 127.0.0.1
  # CLI: --world.tcp-listen-port (default: 43594; valid 1..65535)
  tcp_listen_port: 43594

  # --- TCP timeouts ---
  # CLI: --world.tcp-read-timeout (default: 30s)
  tcp_server_read_timeout: 30s
  # CLI: --world.tcp-write-timeout (default: 2s)
  # Per-write deadline for the client's outbound socket writer, and the
  # budget it gets to drain already-queued frames when the connection is
  # closed. Socket writes run on a per-client writer goroutine, never on
  # the world tick goroutine (SEC1 M-2).
  tcp_server_write_timeout: 2s
  # TCP keepalive idle period before the first probe; 0 disables.
  # CLI: --world.tcp-keepalive-period (default: 30s)
  tcp_keepalive_period: 30s

  # --- Stopping ---
  # CLI: --world.shutdown-save-timeout (default: 1m)
  # How long a world that is told to stop waits for the login service to
  # accept its players' saves, and the bans and mutes it still has. It only
  # takes that long while the login service is away, for example because both
  # are being upgraded; after it, what was not accepted is lost: the players
  # go back to their last autosave, up to 15 minutes. Whatever stops the
  # process must wait longer than this and shutdown_delay together (docker
  # stop waits for 10 seconds, Kubernetes for 30, unless told otherwise).
  shutdown_save_timeout: 1m

  # --- Cache / content ---
  # Cache root; gamemap loads map-pack files from <path>/maps/.
  # CLI: --world.cache-path (default: ./data/pack)
  cache_path: ./data/pack
  # Source content root that enables ::rebuild's in-process PackAll and the midi
  # name->id registry. Empty disables the cheat.
  # CLI: --world.content-path (default: "")
  content_path: ""
  # Watch content_path subdirs and auto-::rebuild on change (debounced 1s).
  # Requires content_path to be set. CLI: --world.content-watch (default: false)
  content_watch: false
  # Build verification for the in-process pack above (::rebuild, content_watch).
  # These are Engine-TS's build.verify / build.verifyFolder / build.verifyPack
  # (BUILD_VERIFY, BUILD_VERIFY_FOLDER, BUILD_VERIFY_PACK), on by default as
  # there. A pack that fails one is abandoned: the error is logged and
  # broadcast, and the world keeps running on the cache it has.
  # `goscape-cli pack` takes the same three as --verify, --verify-folder and
  # --verify-pack.
  #
  # build_verify: every packed archive (title, config, interface, textures,
  # wordenc, sounds) must match the checksum pinned for the reference content
  # tree, and every transmitted config (flo, idk, loc, npc, obj, seq, spotanim,
  # varp) must have a line in pack/<type>.pack and vice versa. Content
  # that is not exactly the pinned reference tree CANNOT pass this: set it to
  # false, as with Engine-TS. New transmitted configs are then given the next
  # free id and written to the .pack file.
  # CLI: --world.build-verify (default: true)
  build_verify: true
  # build_verify_folder: scripts must be in a directory named "scripts",
  # configs in one named "configs" and interfaces in one named "interfaces"
  # (or one level below it). CLI: --world.build-verify-folder (default: true)
  build_verify_folder: true
  # build_verify_pack: every name in pack/texture.pack must have a .png under
  # textures/. CLI: --world.build-verify-pack (default: true)
  build_verify_pack: true
  # Optional PEM RSA private key (PKCS#1/PKCS#8) to decrypt the login block,
  # replacing the built-in default key. The Java client must carry the matching
  # public key. Empty uses the built-in key.
  # CLI: --world.rsa-private-key-path (default: "")
  rsa_private_key_path: ""
  # Path to the wordenc jagfile (chat word-censoring filter data), resolved
  # against the process working directory. Default is the TS-faithful
  # hardcoded relative path; override for embedders that run from a
  # different cwd.
  # CLI: --world.wordenc-path (default: data/raw/wordenc)
  wordenc_path: data/raw/wordenc

  # --- Inter-module connections ---
  # CLI: --world.login-server-address (default: 127.0.0.1:2004)
  login_server_address: 127.0.0.1:2004
  # CLI: --world.login-server-enabled (default: true)
  login_server_enabled: true
  # CLI: --world.friends-server-address (default: 127.0.0.1:2005)
  friends_server_address: 127.0.0.1:2005
  # Connect to the friends server. CLI: --world.friends-server-enabled
  # (default: false; the bundled example sets this true to use the friends module)
  friends_server_enabled: false

  # --- Node / gameplay settings (mirror TS Environment NODE_*) ---
  # World ID, offset by 9. CLI: --world.node-id (default: 10)
  node_id: 10
  # Whether members content is available. CLI: --world.node-members (default: true)
  node_members: true
  # addxp multiplier. CLI: --world.node-xp-rate (default: 1)
  node_xp_rate: 1
  # Max connected clients. CLI: --world.node-max-connected (default: 1000)
  node_max_connected: 1000
  # A drop or pickup worth less than this is not recorded as a wealth event.
  # CLI: --world.node-minimum-wealth-value-event (default: 10)
  node_minimum_wealth_value_event: 10
  # Production mode. While it is off, EVERY player who logs in gets staff level
  # 4, the developer commands included: turn it on for a world other people can
  # reach. It also turns on the login rate limits below and ::reboot, and logs a
  # player out when a script fails.
  # CLI: --world.node-production (default: false)
  node_production: false
  # Max op-14 login attempts per remote IP in a sliding 60s window (production
  # only; 0 disables). CLI: --world.node-ratelimit-address-login (default: 30)
  node_ratelimit_address_login: 30
  # Max op-16/18 login attempts per uid@IP in a sliding 15s window (production
  # only; 0 disables). CLI: --world.node-ratelimit-device-login (default: 5)
  node_ratelimit_device_login: 5

  # --- Debug / dev ---
  # Extra debug info (e.g. missing triggers). CLI: --world.node-debug (default: true)
  node_debug: true
  # Client-side route finding. CLI: --world.node-client-route-finder (default: true)
  node_client_routefinder: true
  # Prefix char for ::debugproc cheats. CLI: --world.node-debugproc-char (default: ~)
  node_debugproc_char: '~'
  # Profile name. CLI: --world.node-profile (default: main)
  node_profile: main
  # Warn about a tick that takes longer than the tick rate, with the time of
  # each phase, and about any script that takes more than 1ms; every 100 ticks,
  # log the size of the world at debug level. CLI: --world.node-debug-profile (default: false)
  node_debug_profile: false
  # CLI: --world.node-debug-socket (default: false)
  node_debug_socket: false

  # --- Advanced / rarely set ---
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: trace, debug, info, warn, error.
  #log_level: info


# ----------------------------------------------------------------------------
# account — portal accounts (SSR web app) + AccountService gRPC surface
#           consumed by the login module and goscape-cli
# ----------------------------------------------------------------------------
account:
  # Run the account module. CLI: --account.enable (code default: false)
  enable: false
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: trace, debug, info, warn, error.
  #log_level: info
  # CLI: --account.http-listen-address (default: 127.0.0.1)
  http_listen_address: 127.0.0.1
  # CLI: --account.http-listen-port (default: 8081)
  http_listen_port: 8081
  # CLI: --account.grpc-listen-address (default: 127.0.0.1)
  grpc_listen_address: 127.0.0.1
  # CLI: --account.grpc-listen-port (default: 2006)
  grpc_listen_port: 2006
  # Externally reachable portal base URL (email links, OAuth redirect). No
  # trailing slash. Required when account.enable=true.
  # CLI: --account.public-url (default: "")
  public_url: ""
  # Maximum characters per portal account.
  # CLI: --account.character-limit (default: 5)
  character_limit: 5
  # Reverse proxies in front of the portal, as CIDRs. X-Forwarded-For is read
  # only when the peer address is in this list; the client address (rate
  # limits, audit rows, sessions) is then the right-most hop that is not itself
  # in the list. Empty = the peer address is the client. Set it when the portal
  # runs behind a proxy: otherwise every visitor shares the proxy's address and
  # the per-address limits apply to the whole site. YAML-only (list); no CLI flag.
  trusted_proxies: []
  # Friends services ("host:port") the account module asks to log an account's
  # characters out of the game. It does so when an admin disables the account
  # and when its password is replaced (changed by the owner, or reset by
  # emailed link): until then a character that was already in the game stayed
  # in it, for as long as it liked. The request is the relay a staff member's
  # kick already uses, so the worlds need nothing new; it carries
  # internal_grpc.token. Empty (the default) = nobody is asked. List every
  # friends service whose worlds can hold a character of these accounts: one
  # per profile on a deployment that runs a friends service per profile.
  # YAML-only (list); no CLI flag.
  friends_server_addresses: []
  # Bearer token guarding the admin gRPC surface. Empty disables every admin
  # RPC. YAML-only (secret); no CLI flag.
  admin_token: ""
  # Bearer token of StaffService, on the same port: what staff software of your
  # own uses to look players and accounts up and to act on them (ban, mute,
  # kick, rename, disable an account, turn a lost two-factor login off, send a
  # message to everybody, have a world stop). It can do less than admin_token,
  # so that a staff portal need not hold that one: no answer has a password
  # link or another secret in it, no group can be changed, and administrators'
  # accounts and staff characters are out of its reach. The software says who
  # did what and why, which goes into the audit log, so give the token to
  # nothing that does not make sure of who its users are. At least 32
  # characters, not the same as admin_token or internal_grpc.token (openssl
  # rand -hex 32). Kicks, messages and stopping worlds need
  # friends_server_addresses. Empty (the default) = every call is refused.
  # YAML-only (secret); no CLI flag.
  staff_token: ""
  # Character-creation gate: an account may create characters iff it is
  # active, email-verified, under the character limit, AND (member of
  # manually_approved OR one of the providers listed here vouches for it).
  #   email    its verified address is enough. One mailbox vouches for one
  #            account ("bob+two@..." is bob's mailbox), a throwaway one for
  #            none; see disposable_email.
  #   discord  a linked Discord account, each good for one account
  #            (providers.discord). Take "email" out to insist on it.
  # Empty = manual approval only. YAML-only (list); no CLI flag.
  gate:
    providers:
      - email
      - discord
  # Corrections to the built-in list of throwaway-mail providers, as bare
  # domains; each covers what is below it too. YAML-only (lists); no CLI flag.
  disposable_email:
    # Also throwaway.
    extra: []
    # Not throwaway, whatever the lists say.
    allow: []
  # argon2id password hashing parameters (RFC 9106).
  argon2:
    # CLI: --account.argon2-memory-kib (default: 65536)
    memory_kib: 65536
    # CLI: --account.argon2-time (default: 2)
    time: 2
    # CLI: --account.argon2-parallelism (default: 1)
    parallelism: 1
    # Passwords hashed at once, each of which takes memory_kib: 4 need 256 MiB.
    # Whoever tries to log in while there are that many waits up to 2 seconds
    # and is turned away after that.
    # CLI: --account.argon2-max-concurrent (default: 4)
    max_concurrent: 4
  # How long records are kept that have no end of their own. The portal deletes
  # what is older when it starts and once an hour. 0 keeps them for good;
  # anything else must be at least 24h.
  retention:
    # Rows of the audit log, bans and mutes given in the game included (the
    # ban itself is on the character and stays in force without its row).
    # CLI: --account.retention-audit-log (default: 8760h, a year)
    audit_log: 8760h
    # Networks an account has logged in from, counted from the last login.
    # CLI: --account.retention-known-networks (default: 4320h, 180 days)
    known_networks: 4320h
  # Deleting an account. Its owner asks for it under Settings (an admin can for
  # an owner who cannot log in), is mailed at once and again three days before
  # the end, and can take it back until then. What is deleted: the address, the
  # password and everything else the portal has about the account, and its
  # characters' saves and hiscores. What stays: the characters' names, so that
  # nobody else is given them, bans and mutes, a hash of a linked Discord
  # account, so that it cannot vouch for another account here, and the audit
  # log's rows without their details. Backups are not reached. Event records
  # that were already sent to Kafka (telemetry) are not either: for those, each
  # deleted character is announced there (AuthEnvelope.account_deleted), again
  # every day for 30 days, and whatever keeps the records has to act on it.
  deletion:
    # How long after the request the account is deleted: at least 24h, or 0 to
    # offer no deletion. CLI: --account.deletion-wait (default: 720h, 30 days)
    wait: 720h
  # Renaming characters. An admin can always do it, on the account's admin page,
  # while the character is not in the game; the character keeps everything it
  # has, and its owner logs in to the game with the new name.
  rename:
    # Let owners do it too, under Settings. Off, because players could not
    # change their names in the game of these revisions. Staff characters, and
    # characters that are banned or muted, stay an admin's to rename.
    # CLI: --account.rename-by-owner (default: false)
    by_owner: false
    # How long after a character was renamed its owner can rename it again,
    # where owners can: at least 24h. An admin does not have to wait.
    # CLI: --account.rename-every (default: 672h, 28 days)
    every: 672h
    # How long nobody else can have the name it had: at least 24h. The
    # character can have it back. CLI: --account.rename-hold (default: 2160h,
    # 90 days)
    hold: 2160h
  # Two-factor login for the portal: a code as well as the password, from an
  # authenticator app (TOTP) or mailed to the account's address (needs smtp).
  # Any account can turn on either under Settings; these keys are not needed for
  # that. It covers the website only: the game client sends a password and
  # nothing else. "Required" below always means the app, because whoever is in
  # the mailbox can also reset the password.
  two_factor:
    # Close the portal's admin pages to an admin account that has not turned
    # it on with an app. The admin gRPC surface (admin_token) is not affected.
    # CLI: --account.two-factor-admin-required (default: false)
    admin_required: false
    # A character with a staff level (account.staff_mod_level above 0) can log
    # in to the game only while its account has it on with an app. The
    # account's other characters are not affected. The game client shows "Login
    # server rejected session. Please try again."; the website's dashboard says
    # why. Only takes effect with login.auth_mode: account.
    # CLI: --account.two-factor-staff-required (default: true)
    staff_required: true
    # Encrypt authenticator secrets at rest (AES-256-GCM): 32 random bytes,
    # base64 (openssl rand -base64 32). Empty = stored as they are. Secrets
    # stored before the key was set stay readable. Once secrets are stored with
    # it, the key must stay: without it those accounts cannot pass the code step
    # until an admin turns their two-factor login off. YAML-only (secret); no
    # CLI flag.
    encryption_key: ""
  # The limit on guessing one account's password. It is per account, and one
  # count covers the website's login form and the game's login together,
  # whatever addresses the attempts come from. After `threshold` wrong
  # passwords in a row, further attempts are refused without the password being
  # looked at until a wait is over: base_delay after the threshold-th wrong
  # password, doubling with each further one, up to max_delay. The right
  # password ends the run; so does reset_after without an attempt; so does a
  # password reset by emailed link. While an account waits, the website answers
  # 429 and the game client shows "Login attempts exceeded". The owner is
  # mailed once per run (when smtp is configured) and the audit log gets one
  # `login.throttled` row.
  #
  # Attempts from a network the account has logged in from before are counted
  # on their own (see `network`), so someone guessing from elsewhere cannot
  # keep the owner out where they usually play. The per-address limits (the
  # world's and the portal's) stay in front of this one.
  login_throttle:
    # Wrong passwords in a row before waits begin. 0 turns the limit off.
    # CLI: --account.login-throttle-threshold (default: 5)
    threshold: 5
    # CLI: --account.login-throttle-base-delay (default: 30s)
    base_delay: 30s
    # CLI: --account.login-throttle-max-delay (default: 15m)
    max_delay: 15m
    # CLI: --account.login-throttle-reset-after (default: 24h)
    reset_after: 24h
  # What counts as "the same place" for an account's known networks: two
  # addresses are one network when they share a prefix of this length. The
  # defaults treat a home connection whose address changes within its
  # provider's block (IPv4 /24) or its delegated prefix (IPv6 /64) as one
  # place. Up to 32 networks are remembered per account, most recent first.
  network:
    # CLI: --account.network-ipv4-prefix (default: 24)
    ipv4_prefix: 24
    # CLI: --account.network-ipv6-prefix (default: 64)
    ipv6_prefix: 64
  # A second factor for game logins. The game client can only send a name
  # and a password, so the account's owner approves the PLACE a game login
  # comes from instead (a network, as defined by `network` above): a login
  # from an approved network goes through on the password, a login from
  # anywhere else is refused (the client shows "Login server rejected
  # session. Please try again."), kept on record, and the owner is mailed.
  # Only takes effect with login.auth_mode: account. It needs the player's
  # real address to reach the world: behind a TCP load balancer that hides
  # it, every player is one network and nothing is gained.
  game_login:
    # Whose logins are held:
    #   off         nobody's; the password alone, as before.
    #   two_factor  accounts with two-factor login. A place is approved by
    #               completing a website login from it (second factor
    #               included), by turning two-factor login on from it, or
    #               with the button on the dashboard, from anywhere. The
    #               link in the mail approves only where the codes come by
    #               mail too, never for an account with an app.
    #   all         every account. One without two-factor login approves
    #               with a link mailed to its address, so this needs
    #               smtp.host; verifying the address approves the place it
    #               is done from, so a new account's first login works.
    # CLI: --account.game-login-confirm-new-address (default: two_factor)
    confirm_new_address: two_factor
    # An approved network lapses after this long without a game login from
    # it. 0: never. Up to 32 are kept per account, most recently used first.
    # CLI: --account.game-login-trust-ttl (default: 2160h)
    trust_ttl: 2160h
    # How long a refused login can be approved for; a login after that opens
    # a new request (and a new mail).
    # CLI: --account.game-login-approval-ttl (default: 1h)
    approval_ttl: 1h
  # Portal cookie session bounds: a session expires idle_ttl after last use,
  # and unconditionally absolute_ttl after login.
  session:
    # CLI: --account.session-idle-ttl (default: 168h)
    idle_ttl: 168h
    # CLI: --account.session-absolute-ttl (default: 720h)
    absolute_ttl: 720h
    # Domain of the session cookie: the portal's own host, or a parent of it.
    # With a parent ("example.com" for a portal at account.example.com) the
    # browser sends the cookie to the sibling hosts too, which is how the
    # game website's and the developer portal's own servers learn who is
    # logged in (they pass the cookie
    # on to GET /api/v1/session). Every host under that domain is then sent
    # the session cookie, so name a domain you control all of. Empty: the
    # portal's host alone.
    # CLI: --account.session-cookie-domain (default: "")
    cookie_domain: ""
  # The sites that share the portal's login: the game website, and the
  # developer portal. The portal keeps the login pages and the session; such a
  # site sends people to
  # <public_url>/login?returnTo=<address> and asks GET /api/v1/session whose
  # session the browser has (contract: GET /api/v1/openapi.yaml).
  website:
    # The sites' origins, exactly as a browser sends them: lower case,
    # scheme and host, no path, no trailing slash, no default port; https
    # when public_url is https. Each may read the session call from the
    # browser (CORS with credentials) and is somewhere returnTo may point.
    # They have to be on the same site as the portal (the same
    # registrable domain): browsers do not send the session cookie along
    # from another site. Empty: nobody but the portal's own pages.
    # Example: ["https://www.example.com", "https://developers.example.com"]
    origins: []
  # OpenID Connect: other software (a forum, a wiki, a chat server) logs people
  # in with their portal account. It never sees the password. Point it at
  # public_url as the issuer; the rest it reads from
  # <public_url>/.well-known/openid-configuration. The first time, people are
  # asked whether they want that, and which of their characters' names they go
  # by. Without clients there is no provider. YAML-only; no CLI flags.
  #
  # What the software is told, by the scopes it asks for:
  #   openid    sub: the account's number. It never changes and never comes
  #             back: this is what the software has to know people by.
  #   profile   preferred_username ("mod_ash"), name and nickname ("Mod Ash").
  #             The name can change.
  #   email     email, email_verified. Only for a client with email: true.
  #   groups    groups: ["staff", "staff-2"] when the character whose name the
  #             person goes by has staff level 2, otherwise empty. Needs what
  #             the game needs of a staff character (two_factor.staff_required).
  oidc:
    # RSA private keys, as PEM files, of at least 2048 bits
    # (openssl genrsa -out oidc.pem 2048). The first one signs, the others are
    # only published. To replace one: add the new key as the second, swap the
    # two a day later, remove the old one a day after that.
    signing_keys: []
    clients: []
    # clients:
    #   - id: forum
    #     # Shown to people.
    #     name: The Forum
    #     # At least 32 characters (openssl rand -hex 32). Software that runs in
    #     # the browser or on people's machines has none: public: true.
    #     secret: ${FORUM_OIDC_SECRET}
    #     public: false
    #     # Where people come back to, to the letter; the software's own
    #     # documentation says which address that is. https, but for loopback.
    #     redirect_uris: ["https://forum.example.com/auth/oidc/callback"]
    #     # Where the software may send people after logging out.
    #     post_logout_redirect_uris: ["https://forum.example.com/"]
    #     # Whether it may be told people's email address.
    #     email: true
  # SMTP relay for verification/reset email. Empty host disables outbound
  # mail. What would be in it is logged instead, links to set a password
  # included, so that is for trying things out.
  smtp:
    # CLI: --account.smtp-host (default: "")
    host: ""
    # CLI: --account.smtp-port (default: 587)
    port: 587
    # Who the mail is from: no-reply@example.com, or
    # "Example <no-reply@example.com>". Needed with a host.
    # CLI: --account.smtp-from (default: "")
    from: ""
    # How the connection is encrypted: "auto" (TLS from the start on port 465,
    # elsewhere STARTTLS when the relay offers it), "starttls" (no mail without
    # it) or "implicit" (TLS from the start on any port).
    # CLI: --account.smtp-tls (default: auto)
    tls: auto
    # YAML-only (secret); no CLI flag.
    username: ""
    # YAML-only (secret); no CLI flag.
    password: ""
  # Third-party identity provider OAuth2 app credentials. YAML-only; no CLI
  # flags (secret-adjacent / secret).
  providers:
    discord:
      client_id: ""
      client_secret: ""
      # Empty = Discord's own addresses. For a stand-in when testing.
      auth_url: ""
      token_url: ""
      api_base: ""


# ----------------------------------------------------------------------------
# hiscore — hiscores read API. Serves public JSON leaderboards over the
#           hiscore tables that the login module populates on logout.
#           Anybody can ask it, up to backstop_rate. Software that people
#           have registered in the developer portal sends a token of the
#           account portal's and has a limit of its own. Under /test it serves
#           the same API with made-up players, for trying software out.
# ----------------------------------------------------------------------------
hiscore:
  # CLI: --hiscore.enable (default: false)
  enable: false
  # Default profile queried when a request does not specify one.
  # CLI: --hiscore.profile (default: main)
  profile: main
  # Cache-Control max-age on API responses. Responses are also ETag'd.
  # CLI: --hiscore.cache-max-age (default: 1m)
  cache_max_age: 1m
  # CLI: --hiscore.default-limit (default: 25)
  default_limit: 25
  # CLI: --hiscore.max-limit (default: 100)
  max_limit: 100
  # Deepest rank reachable by offset paging. Cursor paging is unbounded
  # and is the intended mechanism for bulk reads.
  # CLI: --hiscore.leaderboard-max-rank (default: 500000)
  leaderboard_max_rank: 500000
  # Requests/minute from one address (with IPv6 from one /64) without a token.
  # 0 disables. CLI: --hiscore.backstop-rate (default: 120)
  backstop_rate: 120
  # Reverse proxies in front of it, as CIDRs: only on connections from these is
  # the caller's address taken from X-Forwarded-For. Empty means the
  # connection's own address, which behind a proxy is one address, and so one
  # backstop_rate, for every caller. (No CLI flag.)
  trusted_proxies: []
  # Sites whose scripts may read the replies in a browser, such as
  # https://example.com; "*" is all of them. Without any, only software that is
  # not a web page can use the API. The replies are public and go by no cookie,
  # so "*" shows nobody anything new. (No CLI flag.)
  cors_origins: []
  # Requests/minute of all registered apps together, on top of the limit each
  # has: what developer.apis.hiscores.approval: automatic can add up to. Apps
  # whose limit an administrator has set do not count. 0 disables.
  # CLI: --hiscore.shared-app-rate (default: 6000)
  shared_app_rate: 6000

  # --- HTTP listener (inlined dskit server.Config) ---
  # CLI: --hiscore.http-listen-network (default: tcp)
  http_listen_network: tcp
  # CLI: --hiscore.http-listen-address (default: 127.0.0.1)
  http_listen_address: 127.0.0.1
  # CLI: --hiscore.http-listen-port (default: 8082)
  http_listen_port: 8082

  # --- HTTP server timeouts (inlined dskit server.Config) ---
  # CLI: --hiscore.graceful-shutdown-timeout (default: 30s)
  graceful_shutdown_timeout: 30s
  # CLI: --hiscore.http-read-timeout (default: 30s)
  http_server_read_timeout: 30s
  # CLI: --hiscore.http-write-timeout (default: 30s)
  http_server_write_timeout: 30s
  # CLI: --hiscore.http-idle-timeout (default: 120s)
  http_server_idle_timeout: 120s

  # --- Source-IP logging (inlined dskit server.Config) ---
  # CLI: --hiscore.log-source-ips-enabled (default: true)
  log_source_ips_enabled: true
  # For the request log only; backstop_rate goes by trusted_proxies.
  # Both header and regex blank selects dskit's built-in Forwarded /
  # X-Real-IP / X-Forwarded-For chain — deliberately unlike ondemand, which
  # defaults to cf-connecting-ip for its Cloudflare-fronted deployment.
  # CLI: --hiscore.log-source-ips-header (default: "")
  log_source_ips_header: ""
  # CLI: --hiscore.log-source-ips-regex (default: "")
  log_source_ips_regex: ""
  # Log all matched source IPs instead of only the first.
  # CLI: --hiscore.log-source-ips-full (default: false)
  log_source_ips_full: false
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: trace, debug, info, warn, error.
  #log_level: info
  # How long a client may take to send its request headers (0 = as long as the
  # whole request), and what the request log says: the headers too, all
  # requests at level info, and which headers never. YAML-only.
  #http_server_read_header_timeout: 0s
  #log_request_headers: false
  #log_request_at_info_level_enabled: false
  #log_request_exclude_headers_list: ""


# ----------------------------------------------------------------------------
# feed — the public event feed: which player has reached a new level, and
#        which was deleted, for other people's software. It is a list
#        (/v1/events) and a live stream (/v1/events/stream, Server-Sent
#        Events). Every request needs a token of software that was given access
#        in the developer portal (developer.apis.feed). Players can keep a
#        character out of it in the account portal's settings; staff and banned
#        characters are never in it. Under /test it serves made-up events.
#
#        The worlds send what happens to the login service, which keeps it for
#        7 days and only while a feed is served from the same database: what
#        happened before this module first ran is not in it. Nothing else has
#        to be switched on, and it has nothing to do with telemetry or Kafka.
# ----------------------------------------------------------------------------
feed:
  # CLI: --feed.enable (default: false)
  enable: false
  # Streams an app may have open at once, in each environment. One is enough
  # for everything there is; more are for changing over without a gap. 0 is no
  # limit. CLI: --feed.streams-per-app (default: 3)
  streams_per_app: 3
  # Streams this process serves in all. 0 is no limit.
  # CLI: --feed.max-streams (default: 1000)
  max_streams: 1000
  # Requests/minute from one address (with IPv6 from one /64) with tokens that
  # are not known, which each cost a look at the database. 0 disables.
  # CLI: --feed.backstop-rate (default: 120)
  backstop_rate: 120
  # Reverse proxies in front of it, as CIDRs: only on connections from these is
  # the caller's address taken from X-Forwarded-For. Empty means the
  # connection's own address, which behind a proxy is one address, and so one
  # backstop_rate, for every caller. (No CLI flag.)
  trusted_proxies: []
  # Requests/minute of all registered apps together, on top of the limit each
  # has. Apps whose access or limit an administrator has decided on do not
  # count, so it matters with developer.apis.feed.approval: automatic only.
  # 0 disables. CLI: --feed.shared-app-rate (default: 600)
  shared_app_rate: 600

  # Webhooks: the feed sent to software, instead of asked for. Teams set them
  # up in the developer portal, each with an address of their choosing.
  webhooks:
    # Whether to send. It is off by default because it has this process make
    # requests to other people's servers: over HTTPS only, to port 443 or one
    # from 1024 on, to addresses on the public internet that are not this
    # machine's, and never through a proxy. If several processes have it on,
    # one of them sends, and another takes over when that one ends.
    # CLI: --feed.webhooks-enable (default: false)
    enable: false
    # Addresses, as CIDRs, that may be sent to although they are not on the
    # public internet, or are this machine's own. Anybody who can log in to the
    # developer portal can then have requests made to them, and to every port
    # there that is allowed. YAML only. (default: none)
    allow_networks: []

  # --- HTTP listener (inlined dskit server.Config) ---
  # CLI: --feed.http-listen-network (default: tcp)
  http_listen_network: tcp
  # CLI: --feed.http-listen-address (default: 127.0.0.1)
  http_listen_address: 127.0.0.1
  # CLI: --feed.http-listen-port (default: 8086)
  http_listen_port: 8086

  # --- HTTP server timeouts (inlined dskit server.Config) ---
  # These are for ordinary requests; a stream has its own.
  # CLI: --feed.graceful-shutdown-timeout (default: 30s)
  graceful_shutdown_timeout: 30s
  # CLI: --feed.http-read-timeout (default: 30s)
  http_server_read_timeout: 30s
  # CLI: --feed.http-write-timeout (default: 30s)
  http_server_write_timeout: 30s
  # CLI: --feed.http-idle-timeout (default: 120s)
  http_server_idle_timeout: 120s

  # --- Source-IP logging (inlined dskit server.Config) ---
  # For the request log only; backstop_rate goes by trusted_proxies.
  # CLI: --feed.log-source-ips-enabled (default: true)
  log_source_ips_enabled: true
  # Both header and regex blank selects dskit's built-in Forwarded /
  # X-Real-IP / X-Forwarded-For chain.
  # CLI: --feed.log-source-ips-header (default: "")
  log_source_ips_header: ""
  # CLI: --feed.log-source-ips-regex (default: "")
  log_source_ips_regex: ""
  # CLI: --feed.log-source-ips-full (default: false)
  log_source_ips_full: false
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: trace, debug, info, warn, error.
  #log_level: info
  # How long a client may take to send its request headers (0 = as long as the
  # whole request), and what the request log says: the headers too, all
  # requests at level info, and which headers never. YAML-only.
  #http_server_read_header_timeout: 0s
  #log_request_headers: false
  #log_request_at_info_level_enabled: false
  #log_request_exclude_headers_list: ""


# ----------------------------------------------------------------------------
# playerdata — the player data API: what a player lets other people's software
#              see of one of their characters. What there is so far is the
#              history of their experience (/v1/player/experience). Every
#              request needs a token that the player agreed to on the account
#              portal, for software that an administrator gave access in the
#              developer portal (developer.apis.playerdata). Players end it in
#              the account portal's settings, and it ends by itself when it is
#              not used for 90 days. Under /test it has made-up players.
#
#              While this module runs, the login service keeps what every
#              player gains in each skill, hour by hour, for 365 days, whether
#              or not they use such software: what they gained before it first
#              ran is not in it. It has nothing to do with telemetry or Kafka.
# ----------------------------------------------------------------------------
playerdata:
  # CLI: --playerdata.enable (default: false)
  enable: false
  # Game profile that is read when a request names none; see hiscore.profile.
  # CLI: --playerdata.profile (default: main)
  profile: main
  # Requests/minute from one address (with IPv6 from one /64) with tokens that
  # have not been seen before, which each cost a look at the database. An app has a new token for
  # each of its players every hour. 0 disables.
  # CLI: --playerdata.backstop-rate (default: 600)
  backstop_rate: 600
  # Reverse proxies in front of it, as CIDRs: only on connections from these is
  # the caller's address taken from X-Forwarded-For. Empty means the
  # connection's own address, which behind a proxy is one address, and so one
  # backstop_rate, for every caller. (No CLI flag.)
  trusted_proxies: []

  # --- HTTP listener (inlined dskit server.Config) ---
  # CLI: --playerdata.http-listen-network (default: tcp)
  http_listen_network: tcp
  # CLI: --playerdata.http-listen-address (default: 127.0.0.1)
  http_listen_address: 127.0.0.1
  # CLI: --playerdata.http-listen-port (default: 8087)
  http_listen_port: 8087

  # --- HTTP server timeouts (inlined dskit server.Config) ---
  # CLI: --playerdata.graceful-shutdown-timeout (default: 30s)
  graceful_shutdown_timeout: 30s
  # CLI: --playerdata.http-read-timeout (default: 30s)
  http_server_read_timeout: 30s
  # CLI: --playerdata.http-write-timeout (default: 30s)
  http_server_write_timeout: 30s
  # CLI: --playerdata.http-idle-timeout (default: 120s)
  http_server_idle_timeout: 120s

  # --- Source-IP logging (inlined dskit server.Config) ---
  # For the request log only; backstop_rate goes by trusted_proxies.
  # CLI: --playerdata.log-source-ips-enabled (default: true)
  log_source_ips_enabled: true
  # Both header and regex blank selects dskit's built-in Forwarded /
  # X-Real-IP / X-Forwarded-For chain.
  # CLI: --playerdata.log-source-ips-header (default: "")
  log_source_ips_header: ""
  # CLI: --playerdata.log-source-ips-regex (default: "")
  log_source_ips_regex: ""
  # CLI: --playerdata.log-source-ips-full (default: false)
  log_source_ips_full: false
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: trace, debug, info, warn, error.
  #log_level: info
  # How long a client may take to send its request headers (0 = as long as the
  # whole request), and what the request log says: the headers too, all
  # requests at level info, and which headers never. YAML-only.
  #http_server_read_header_timeout: 0s
  #log_request_headers: false
  #log_request_at_info_level_enabled: false
  #log_request_exclude_headers_list: ""


# ----------------------------------------------------------------------------
# website — the game's website: news, hiscores, how many players are online.
#           It has no accounts and writes nothing. People log in at the account
#           portal, and the website asks the portal who is looking at it. Give
#           it a host name of its own beside the portal's (www.example.com and
#           account.example.com).
# ----------------------------------------------------------------------------
website:
  # CLI: --website.enable (default: false)
  enable: false
  # Address people reach the website under: a lower-case scheme and host, no
  # path and no trailing slash, such as https://www.example.com. Required when
  # enabled. For a shared login, name the same value in account.website.origins.
  # CLI: --website.public-url (default: "")
  public_url: ""
  # Name of the site. CLI: --website.title (default: goscape)
  title: goscape
  # Where "Play now" leads. Empty leaves the link out.
  # CLI: --website.play-url (default: "")
  play_url: ""
  # Game profile whose hiscores and players online are shown.
  # CLI: --website.profile (default: main)
  profile: main
  # Directory with the news, one Markdown file an item. Empty means no news.
  # A file is named after its date and its address, 2026-12-27-new-world.md,
  # and starts with its title ("# A new world"); its first paragraph also
  # stands on the front page. An item dated in the future appears on its day
  # (UTC). The directory is read again every 15 seconds, so nothing has to be
  # restarted; a file that cannot be used is named in the log. HTML in a file is
  # left out, and pictures are not shown.
  # CLI: --website.news-dir (default: "")
  news_dir: ""
  portal:
    # Public address of the account portal: its account.public_url. Empty means
    # a site nobody logs in to. The portal needs two settings of its own for
    # this: account.website.origins, to send people back to the website, and
    # account.session.cookie_domain, so that the website is sent the session
    # (not needed when both are on one host name, as on a development machine).
    # CLI: --website.portal-url (default: "")
    url: ""
    # Address this process reaches the portal under, when that is not the public
    # one, such as http://127.0.0.1:8081. CLI: --website.portal-internal-url
    # (default: "", meaning url)
    internal_url: ""
  # Reverse proxies in front of the website, as CIDRs: only on connections from
  # these is the visitor's address taken from X-Forwarded-For. Empty means the
  # connection's own address, which behind a proxy is one address, and so one
  # request_limit, for every visitor. (No CLI flag.)
  trusted_proxies: []
  # Pages one address (with IPv6 one /64) may ask for in a minute. 0 switches
  # the limit off. CLI: --website.request-limit (default: 120)
  request_limit: 120

  # --- HTTP listener (inlined dskit server.Config) ---
  # CLI: --website.http-listen-network (default: tcp)
  http_listen_network: tcp
  # CLI: --website.http-listen-address (default: 127.0.0.1)
  http_listen_address: 127.0.0.1
  # CLI: --website.http-listen-port (default: 8084)
  http_listen_port: 8084

  # --- HTTP server timeouts (inlined dskit server.Config) ---
  # CLI: --website.graceful-shutdown-timeout (default: 30s)
  graceful_shutdown_timeout: 30s
  # CLI: --website.http-read-timeout (default: 30s)
  http_server_read_timeout: 30s
  # CLI: --website.http-write-timeout (default: 30s)
  http_server_write_timeout: 30s
  # CLI: --website.http-idle-timeout (default: 120s)
  http_server_idle_timeout: 120s

  # --- Source-IP logging (inlined dskit server.Config) ---
  # For the request log only; request_limit goes by trusted_proxies.
  # CLI: --website.log-source-ips-enabled (default: true)
  log_source_ips_enabled: true
  # CLI: --website.log-source-ips-header (default: "")
  log_source_ips_header: ""
  # CLI: --website.log-source-ips-regex (default: "")
  log_source_ips_regex: ""
  # CLI: --website.log-source-ips-full (default: false)
  log_source_ips_full: false
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: trace, debug, info, warn, error.
  #log_level: info
  # How long a client may take to send its request headers (0 = as long as the
  # whole request), and what the request log says: the headers too, all
  # requests at level info, and which headers never. YAML-only.
  #http_server_read_header_timeout: 0s
  #log_request_headers: false
  #log_request_at_info_level_enabled: false
  #log_request_exclude_headers_list: ""


# ----------------------------------------------------------------------------
# developer — the developer portal: the site on which people register the
#             software they write for the APIs. They log in with their account
#             (at the account portal, which this needs), work alone or in teams,
#             and get an id and secrets for each app, for testing and for
#             production. They ask for access to an API here, see how much
#             their apps ask for, and the account portal's administrators
#             decide and set limits, under /admin. Give it a host name of its
#             own beside the portal's (developers.example.com and
#             account.example.com).
# ----------------------------------------------------------------------------
developer:
  # CLI: --developer.enable (default: false)
  enable: false
  # Address people reach the site under: a lower-case scheme and host, no path
  # and no trailing slash, such as https://developers.example.com. Required when
  # enabled. Name the same value in account.website.origins.
  # CLI: --developer.public-url (default: "")
  public_url: ""
  # Name of the site. CLI: --developer.title (default: goscape developers)
  title: goscape developers
  portal:
    # Public address of the account portal: its account.public_url. Required
    # when enabled. The portal needs two settings of its own for this:
    # account.website.origins, to send people back to this site, and
    # account.session.cookie_domain, so that this site is sent the session (not
    # needed when both are on one host name, as on a development machine).
    # People need a verified address and two-factor login with an authenticator
    # app there before they can register anything here.
    # CLI: --developer.portal-url (default: "")
    url: ""
    # Address this process reaches the portal under, when that is not the public
    # one, such as http://127.0.0.1:8081. CLI: --developer.portal-internal-url
    # (default: "", meaning url)
    internal_url: ""
  limits:
    # Teams one person can lead before they can create no more. Everybody also
    # has a personal team, which does not count.
    # CLI: --developer.teams-per-person (default: 5)
    teams_per_person: 5
    # CLI: --developer.apps-per-team (default: 10)
    apps_per_team: 10
    # People one team can have, open invitations included.
    # CLI: --developer.members-per-team (default: 25)
    members_per_team: 25
  # The APIs that are offered.
  apis:
    hiscores:
      # Address software reaches the hiscores API under, without the version:
      # what comes before /v1, such as https://api.example.com. Empty means it
      # is not offered: it is not listed, and no app can get access to it.
      # CLI: --developer.hiscores-url (default: "")
      url: ""
      # How an app gets access to it in production: "automatic", at once, or
      # "review", once an administrator has said yes. The test environment is
      # open to every app either way.
      # CLI: --developer.hiscores-approval (default: automatic)
      approval: automatic
      # Requests a minute an app may make, unless an administrator sets another
      # limit for it. Changing this does not change the apps that have access.
      # CLI: --developer.hiscores-per-minute (default: 600)
      per_minute: 600
    feed:
      # The same for the event feed, such as https://feed.example.com.
      # CLI: --developer.feed-url (default: "")
      url: ""
      # CLI: --developer.feed-approval (default: review)
      approval: review
      # Opening a stream is one request, however long it lasts.
      # CLI: --developer.feed-per-minute (default: 60)
      per_minute: 60
    playerdata:
      # The same for the player data API, such as https://players.example.com.
      # CLI: --developer.playerdata-url (default: "")
      url: ""
      # Here an administrator looks at every app: "automatic" is refused. Each
      # player is asked as well.
      # CLI: --developer.playerdata-approval (default: review)
      approval: review
      # For all of an app's players together.
      # CLI: --developer.playerdata-per-minute (default: 120)
      per_minute: 120
  # Reverse proxies in front of the site, as CIDRs; see website.trusted_proxies.
  # (No CLI flag.)
  trusted_proxies: []
  # Pages one address (with IPv6 one /64) may ask for in a minute. 0 switches
  # the limit off. CLI: --developer.request-limit (default: 120)
  request_limit: 120

  # --- HTTP listener (inlined dskit server.Config) ---
  # CLI: --developer.http-listen-network (default: tcp)
  http_listen_network: tcp
  # CLI: --developer.http-listen-address (default: 127.0.0.1)
  http_listen_address: 127.0.0.1
  # CLI: --developer.http-listen-port (default: 8085)
  http_listen_port: 8085

  # --- HTTP server timeouts (inlined dskit server.Config) ---
  # CLI: --developer.graceful-shutdown-timeout (default: 30s)
  graceful_shutdown_timeout: 30s
  # CLI: --developer.http-read-timeout (default: 30s)
  http_server_read_timeout: 30s
  # CLI: --developer.http-write-timeout (default: 30s)
  http_server_write_timeout: 30s
  # CLI: --developer.http-idle-timeout (default: 120s)
  http_server_idle_timeout: 120s

  # --- Source-IP logging (inlined dskit server.Config) ---
  # For the request log only; request_limit goes by trusted_proxies.
  # CLI: --developer.log-source-ips-enabled (default: true)
  log_source_ips_enabled: true
  # CLI: --developer.log-source-ips-header (default: "")
  log_source_ips_header: ""
  # CLI: --developer.log-source-ips-regex (default: "")
  log_source_ips_regex: ""
  # CLI: --developer.log-source-ips-full (default: false)
  log_source_ips_full: false
  # Per-module log level override (yaml-only; no CLI flag); falls back to the
  # top-level log_level. Valid levels: trace, debug, info, warn, error.
  #log_level: info
  # How long a client may take to send its request headers (0 = as long as the
  # whole request), and what the request log says: the headers too, all
  # requests at level info, and which headers never. YAML-only.
  #http_server_read_header_timeout: 0s
  #log_request_headers: false
  #log_request_at_info_level_enabled: false
  #log_request_exclude_headers_list: ""


# ----------------------------------------------------------------------------
# telemetry — OpenTelemetry providers + optional Kafka event export
# ----------------------------------------------------------------------------
# An invisible module: it is never a `target`, it is pulled in by login and
# world, and it runs whenever its own `enabled:` is true. Enabling it boots the
# global OTel meter / tracer / logger providers and, when `kafka.brokers` is
# non-empty, installs the buffering Emitter that the engine's emit call sites
# (login, world, wealth) write to. With `brokers` left empty the module is
# otlp-only: metrics and traces are exported, no Kafka client is created,
# and events keep landing in the built-in no-op sink. Disabled — the default —
# there are no providers, no Emitter and no Kafka client at all.
#
# Enabling it is also what makes a world record its own metrics
# (goscape.world.*): players and NPCs in the world, the time each cycle and
# each of its phases took, bytes exchanged with clients, how long the login
# server took to answer, and what the most expensive scripts cost. There is
# no separate switch; with the module off the world measures nothing.
#
# NOTE: the switch is spelled `enabled:` here, not `enable:` as the game
# modules above spell it.
telemetry:
  # CLI: --telemetry.enabled (default: false)
  enabled: false

  kafka:
    # Seed brokers (host:port). Empty selects otlp-only mode, above; at least
    # one entry is required to export events. (yaml-only; no CLI flag.)
    brokers: []
    # CLI: --telemetry.kafka.client-id (default: goscape)
    client_id: goscape

  otlp:
    # OTLP gRPC collector endpoint; required whenever the module is enabled.
    # CLI: --telemetry.otlp.endpoint (default: localhost:4317)
    endpoint: localhost:4317
    # Connect to the collector without TLS.
    # CLI: --telemetry.otlp.insecure (default: true)
    insecure: true
    # Trace sampling ratio, in [0.0, 1.0].
    # CLI: --telemetry.otlp.sample-ratio (default: 0.01)
    sample_ratio: 0.01

  # Capacity of the in-process event buffer. It drops the oldest record when
  # full, so an unreachable broker costs events, never game ticks.
  # CLI: --telemetry.ring-buffer-size (default: 65536)
  ring_buffer_size: 65536
  # Cadence at which the shipper drains that buffer into Kafka.
  # CLI: --telemetry.drain-interval (default: 10ms)
  drain_interval: 10ms
  # Maximum records drained per tick.
  # CLI: --telemetry.drain-batch-max (default: 1024)
  drain_batch_max: 1024
  # Budget for the final flush at shutdown.
  # CLI: --telemetry.stop-timeout (default: 5s)
  stop_timeout: 5s


# ----------------------------------------------------------------------------
# packetcapture — optional wire-packet export to Kafka (pkg/tapper implementation)
# ----------------------------------------------------------------------------
# An invisible module pulled in by world. Enabled, it supplies the Tapper the
# world module hands every inbound and outbound game packet to, encodes them as
# events.v1 envelopes and ships them to Kafka. Disabled — the default — world
# gets the built-in no-op Tapper and the tap costs one interface call per
# packet. Like telemetry, the switch is spelled `enabled:`.
packetcapture:
  # CLI: --packetcapture.enabled (default: false)
  enabled: false
  # Capacity of the capture buffer (valid 1..1048576). Drops the oldest record
  # when full, so an unreachable broker never stalls the world tick.
  # CLI: --packetcapture.ring-buffer-size (default: 65536)
  ring_buffer_size: 65536
  # Cadence at which the shipper drains that buffer into Kafka.
  # CLI: --packetcapture.drain-interval (default: 10ms)
  drain_interval: 10ms
  # Maximum records drained per tick.
  # CLI: --packetcapture.drain-batch-max (default: 1024)
  drain_batch_max: 1024
  # Budget for the final flush at shutdown.
  # CLI: --packetcapture.stop-timeout (default: 5s)
  stop_timeout: 5s
  kafka:
    # Seed brokers (host:port). Empty inherits telemetry.kafka.brokers, so on a
    # server that already exports events the only knob to flip is
    # packetcapture.enabled. (yaml-only; no CLI flag.)
    brokers: []
    # CLI: --packetcapture.kafka.client-id (default: goscape)
    client_id: goscape
    # Destination topic. Consumers are keyed on this name; change it only
    # together with them.
    # CLI: --packetcapture.kafka.topic (default: events.replay_packets)
    topic: events.replay_packets
```
