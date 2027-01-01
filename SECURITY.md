# Security policy

## Reporting a vulnerability

Report privately through GitHub: **Security → Report a vulnerability** on this
repository. Please do not open a public issue for anything exploitable against a
running server.

Include the revision branch you are on (`rev-225` … `rev-291`), since the ports
share most of their code but not all of it.

## Supported branches

Each `rev-N` branch is a complete port of one game revision, and all of them are
maintained. Fixes normally land on the newest branch (`rev-291`)
and are backported to the others where the code is shared. `main` carries
documentation only.

The logins, the account portal, the websites and the APIs are the same on every
branch and live in
[goscape-services](https://github.com/goscape/goscape-services). Report what you
find in them here or there, whichever you like.

## Trust model

**By default this server assumes a trusted network between its own modules.**
Only some of its listeners are meant to face the internet. Getting this wrong is
the most likely way to be compromised, so it is written out here rather than
left implied.

| Listener | Default port | Exposure |
|---|---|---|
| `world` TCP | 43594 | Public — this is the game |
| `ondemand` HTTP | 8080 | Public — serves the game cache |
| `hiscore` HTTP | 8082 | Public — read-only JSON, rate limits by address and by app |
| `feed` HTTP | 8086 | Public when enabled — read-only, every request needs an app's token |
| `playerdata` HTTP | 8087 | Public when enabled — read-only, every request needs a token that a player agreed to |
| `account` portal HTTP | 8081 | Public when enabled — the player portal |
| `website` HTTP | 8084 | Public when enabled — the game's website, read-only |
| `developer` HTTP | 8085 | Public when enabled — the developer portal |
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
reach port 2006 can test passwords against it directly, slowed only by the
per-account limit on guessing (`account.login_throttle`). Neither token opens
the other's RPCs.

The same port serves `StaffService` for staff software of the operator's own,
with a third token (`account.staff_token`; when empty, every call is refused).
Whoever holds it can ban, mute, kick and rename players, disable their
accounts, turn their two-factor login off, and stop worlds. It cannot take an
account over or make anybody an administrator, and it cannot change an
administrator's account or a staff character. It reads what the portal's admin
pages show, players' email addresses included.

Every module defaults to binding `127.0.0.1`. A single-host deployment running
`--target all` is therefore closed by default, and it stays that way as long as
you do not move those three gRPC listeners onto a public address. If you split
modules across hosts, set `internal_grpc.token` and put them on a private
network or a VPN.

### Kubernetes

The [Helm chart](https://github.com/goscape/helm-charts) binds every module to `0.0.0.0` inside the pod, which is normal —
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
- **Two-factor login is off until an account turns it on, and in the game it is
  the place, not a code.** A portal account can add a code to its website login
  under Settings, from an authenticator app (TOTP) or by mail. A mailed code
  stops somebody who has the password alone, not somebody who reads the mailbox,
  so it does not count where two-factor login is required (staff characters, the
  admin pages, the developer portal). The game client can send a name and a password and nothing else,
  so for such an account a game login is let through only from a network its
  owner has approved (`account.game_login.confirm_new_address`, default
  `two_factor`; `all` extends it to every account, by mailed link; `off` is the
  password alone). This needs the world to see the player's real address: behind
  a TCP load balancer that hides it, every player is one network and nothing is
  gained. A password reset by email sets a new game password without a code, but
  does not approve a place. `account.two_factor.admin_required` makes it a
  condition for the portal's admin pages; `account.two_factor.encryption_key`
  encrypts the stored secrets. Someone who has lost the authenticator and the
  recovery codes is let back in by an admin (the account's admin page turns it
  off), and the only admin by deleting the account's row from `portal_totp`.
- **`account.trusted_proxies` is empty by default.** The portal then takes the
  connection's peer address for the client's. Behind a reverse proxy that is the
  proxy for every visitor, and the per-address limits (registrations, logins,
  mail) become one bucket for the whole site: list the proxy there.
- **Guessing an account's password is limited per account**, across the website
  and the game together (`account.login_throttle`: waits from the fifth wrong
  password in a row, 30 seconds doubling to 15 minutes). It applies to portal
  accounts only; `login.auth_mode: local` has the per-address limits and nothing
  else. A new portal password that is among the first anybody would try is
  refused; one set before that rule existed keeps working, and nothing is
  checked against lists of leaked passwords.
- **`account.session.cookie_domain`** hands the portal's session cookie to every
  site under that domain. That is how the website and the developer portal see who is logged in; it also
  means that whoever runs any site there can act as the people who visit it. Set
  it only on a domain whose sites are all yours.
- **`account.oidc` lets other software log people in**, and is off without
  `clients`. Whoever has the signing key (`signing_keys`) can log in to every
  one of those sites as anybody, so keep the file readable by the server alone.
  A site keeps its own login after the portal's has ended: disabling an account
  or changing its password does not log it out there.
- **`trusted_proxies` of `website`, `developer`, `hiscore`, `feed` and
  `playerdata` is empty by default**, with the same consequence for their limits
  on requests as `account.trusted_proxies` above. The three APIs used to believe
  any address that a caller put in a `Forwarded`, `X-Real-IP` or
  `X-Forwarded-For` header, so that their `backstop_rate` stopped nobody who
  changed it; now only a listed proxy is believed, and only its
  `X-Forwarded-For`.
- **An app's secret is shown once**, on the developer portal's answer to creating
  it, and stored as a hash. Whoever leaves a team may still know the secrets of
  its apps: the team has to replace those. A deleted secret, a paused app and a
  disabled owner take effect at the APIs within about ten seconds, tokens
  included, and end the app's live streams within twenty. What these tokens open is the operator's data that is public anyway.
- **What is a player's own takes two yeses**: an administrator's, for the app,
  which cannot be made automatic, and the player's, for one character at a time.
  A player's token is good for an hour and for that character alone; the refresh
  token that goes with it is good until the player ends it (Settings in the
  account portal), or for 90 days without use, and takes the app's secret as
  well. Codes and tokens are stored as hashes. An app is told only the
  character's id and name: not the address, and not that another character is the
  same person's.
- **`playerdata` keeps when people played.** While it is enabled, what every
  player gains is written down by the hour and kept for a year, whether or not
  they use an app; nobody but the operator and the apps they agreed to can see
  it. It is deleted with the account.
- **Automatic access to an API is bounded by `hiscore.shared_app_rate`**, not by
  how many apps there are: anybody with an account can register several. Set
  `developer.apis.hiscores.approval: review` to look at each one first.
- **The event feed tells when somebody is playing.** A level-up has the time to
  the second. That is what it is for, and it is why access is given after a
  review by default (`developer.apis.feed.approval`), and why players can keep a
  character out of it (Settings in the account portal). Staff and banned
  characters are left out always. It never says that a character is left out,
  nor which characters belong to one person.
- **`feed.webhooks.enable` lets other people choose where this server sends
  requests.** That is why it is off by default. It connects over HTTPS only, to
  port 443 or one from 1024 on, and looks at the address right before it
  connects: it has to be on the public internet and not this machine's own, so a
  name that leads into your network is refused, also if it did not when it was
  set up. Redirects are not followed, no proxy is used, and what the other side
  answers is not shown to anybody. Nothing is sent to an address before it has
  answered a challenge with the webhook's secret. `feed.webhooks.allow_networks`
  takes networks out of this check; whoever can log in to the developer portal
  can then have requests made to them. If the machine is in a network whose
  other hosts have public addresses, keep it from them with a firewall.
- **The secrets of webhooks are in the database as they are**, not as hashes:
  signing takes the secret itself. Whoever reads them can pass for this server
  to the software of the teams, and can do nothing here. Teams can replace theirs
  at any time.
- **`ondemand.debug_status_enabled`** exposes tick and player-count information
  when enabled. It defaults to off; leave it off on a public server.

## Scope

Bugs in this server's own handling of untrusted input — the RS2 protocol, HTTP
endpoints, the portal, RuneScript execution — are in scope. Exposing an
internal-only listener to the internet, as described above, is a deployment
choice rather than a vulnerability in the code.
