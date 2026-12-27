# Security policy

## Reporting a vulnerability

Report privately through GitHub: **Security → Report a vulnerability** on this
repository. Please do not open a public issue for anything exploitable against a
running server.

Include the revision branch you are on (`rev-225` … `rev-274`), since the ports
share most of their code but not all of it.

## Supported branches

Each `rev-N` branch is a complete, self-contained port of one game revision, and
all of them are maintained. Fixes normally land on the newest branch (`rev-274`)
and are backported to the others where the code is shared. `main` carries
documentation only.

## Trust model

**By default this server assumes a trusted network between its own modules.**
Only some of its listeners are meant to face the internet. Getting this wrong is
the most likely way to be compromised, so it is written out here rather than
left implied.

| Listener | Default port | Exposure |
|---|---|---|
| `world` TCP | 43594 | Public — this is the game |
| `ondemand` HTTP | 8080 | Public — serves the game cache |
| `hiscore` HTTP | 8082 | Public — read-only JSON, coarse rate limit |
| `account` portal HTTP | 8081 | Public when enabled — the player portal |
| `website` HTTP | 8084 | Public when enabled — the game's website, read-only |
| `login` gRPC | 2004 | **Internal only** |
| `friends` gRPC | 2005 | **Internal only** |
| `account` gRPC | 2006 | **Internal only** |

Out of the box `login` and `friends` have **no authentication and no transport
security**. Any client that can reach those ports can do everything a world node
can do: read and modify accounts, saves, and friends data, and ban, mute or kick
players. `login` also registers gRPC server reflection, so its full schema is
discoverable.

**Set `internal_grpc.token` to close that.** It is one shared secret, the same
value on every goscape process. With it, `login` and `friends` refuse every call
that does not carry it (the two streams and reflection included), the world
presents it, and the account service asks the login server for it. Only the gRPC
health service stays open, because a probe cannot send a token. A world that
lacks the token, or holds a different one, is refused, and its players are told
the login server is offline. A service that listens on a non-loopback address
without a token says so in its log at startup.

The token travels in clear text, since the services dial each other without TLS.
It stops a caller that can merely reach the port; it does not stop one that can
read the traffic between your services. Keep the private network, the VPN or the
network policy as well.

`account`'s gRPC surface authenticates its admin RPCs with a separate bearer
token (`account.admin_token`; when empty, every admin RPC is refused).
`VerifyGameLogin` is the login module's RPC, called on every game login, and the
admin token does not apply to it. Without `internal_grpc.token`, anyone who can
reach port 2006 can test passwords against it directly, with none of the
portal's limits in the way. Neither token opens the other's RPCs.

Every module defaults to binding `127.0.0.1`. A single-host deployment running
`--target all` is therefore closed by default, and it stays that way as long as
you do not move those three gRPC listeners onto a public address. If you split
modules across hosts, set `internal_grpc.token` and put them on a private
network or a VPN.

### Kubernetes

The Helm chart binds every module to `0.0.0.0` inside the pod, which is normal —
the pod boundary is the isolation. But `networkPolicy.enabled` defaults to
`false`, so on a cluster with no default-deny policy, any pod can reach the
login/friends gRPC ports. Set `goscape.internalGrpc.existingSecret` (the chart's
value for `internal_grpc.token`) on every release, and `networkPolicy.enabled=true`
in `Management` mode; see the chart README for what each does and does not cover.

## Known weak defaults

- **The built-in login RSA key is public.** `pkg/io/protocol/rsakey.go` compiles
  in a 512-bit key whose private exponent is in this repository, because the
  matching public key is baked into the stock Java client. Anyone can decrypt the
  login block of a server using it. Generate your own with `goscape-cli rsa gen`,
  point `world.rsa_private_key_path` at it, and rebuild your client with the
  matching public key.
- **`world.node_production` is `false` by default, and then every player who logs
  in gets staff level 4**, the developer commands included. That is upstream's
  behaviour and suits a world on your own machine. Set it to `true` before other
  people can reach the world. The server warns at startup when the world listens
  on more than the loopback address without it, and the Helm chart sets it.
- **`login.auth_mode: local` hashes with bcrypt** and auto-registers accounts on
  first login by default (`login.auto_register`). The portal path
  (`auth_mode: account`) uses argon2id and does not auto-register.
- **Two-factor login covers the portal only, and is off until an account turns
  it on.** A portal account can add a code from an authenticator app (TOTP) to
  its website login under Settings. The game client's login is the password
  alone, and a password reset by email sets a new game password without a code.
  `account.two_factor.admin_required` makes it a condition for the portal's
  admin pages; `account.two_factor.encryption_key` encrypts the stored secrets.
  Someone who has lost the authenticator and the recovery codes is let back in
  by an admin (the account's admin page turns it off), and the only admin by
  deleting the account's row from `portal_totp`.
- **`account.trusted_proxies` is empty by default.** The portal then takes the
  connection's peer address for the client's. Behind a reverse proxy that is the
  proxy for every visitor, and the per-address limits (registrations, logins,
  mail) become one bucket for the whole site: list the proxy there.
- **`account.session.cookie_domain`** hands the portal's session cookie to every
  site under that domain. That is how the website sees who is logged in; it also
  means that whoever runs any site there can act as the people who visit it. Set
  it only on a domain whose sites are all yours.
- **`website.trusted_proxies` is empty by default**, with the same consequence for
  the website's limit on requests as `account.trusted_proxies` above.
- **`ondemand.debug_status_enabled`** exposes tick and player-count information
  when enabled. It defaults to off; leave it off on a public server.
- **`hiscore.trust_gateway_headers`** makes the module believe `X-Consumer-*`
  request headers. Enable it only behind a gateway that sets them, or callers can
  mint a fresh rate-limit bucket per request.

## Scope

Bugs in this server's own handling of untrusted input — the RS2 protocol, HTTP
endpoints, the portal, RuneScript execution — are in scope. Exposing an
internal-only listener to the internet, as described above, is a deployment
choice rather than a vulnerability in the code.
