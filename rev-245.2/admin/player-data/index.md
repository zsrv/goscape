# Player data

`playerdata` shows other people's software what is a player's own, once that player has said yes. What there is so far is the **history of a character's experience**: how much it gained in each skill, hour by hour. A progress tracker can draw a week of training with it, and a planner can work out how long a goal will take. It is a **goscape extension** with no equivalent in upstream Engine-TS.

The hiscores say where a player stands, to everybody. A history also says **when they played**, which is nobody's business but theirs. That is why it takes two yeses that the other APIs do not:

1. **An administrator's, for the software.** Every request is looked at; there is no way to give access automatically.
2. **The player's, for one of their characters.** They are asked in the account portal, and can end it there.

## What a player sees

The software sends the player to the account portal, where they log in if they are not. The page says who asks, which site they came from, and what the software will see, including that it shows when they were playing. The player picks **one character** and presses *Allow* or *Cancel*, and is sent back.

Then they get a mail that says which app sees which character. In the portal under *Settings*, "Apps that see your characters", they find every app they agreed to, when it last asked, and a *Disconnect* button, which works within ten seconds. An app that makes no use of a yes for **90 days** loses it.

A yes also stops counting when the character is deleted or becomes staff, and while the account is disabled.

> [!NOTE]
>
> **What an app is never told**
>
> The player's email address, their account, and which other characters are theirs. An app that was given two characters of one person is not told that they belong together. It is also told nothing about characters that the player did not pick, not even how many there are.
>
> Somebody who gives the same app two of their characters should know that its maker can put two and two together, for example because both came from the same browser.

## What is kept, and about whom

> [!WARNING]
>
> **While this module runs, every player's history is kept**
>
> What a player gains is written down by the hour from the moment the module first runs, **whether or not that player uses any app**: a player who connects one later wants to see more than the present day. Nobody but you and the apps they agree to can see it. If your players expect to be told what you keep, tell them this.

- One row for each character, skill and hour in which something was gained, with the amount, and the experience and level at the end of it. Somebody who trains three skills for four hours a day makes about 4,400 rows a year.
- It is kept for **365 days**, and deleted with the [account](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#deleting-an-account>).
- Characters with a staff level above 1 have no history, and experience that staff give with a command is not in anybody's.
- After you switch the module off, it goes on being written for another seven days, so that a pause for maintenance leaves no gap. After that nothing is added, and what there is goes as it gets old.

There is nothing to switch on in the worlds. A world adds up what its players gain and reports it once a minute to the login service it already uses, which writes it to the database. It never waits for that: while the login service is away, the world goes on adding up and reports later. A world that crashes loses what was gained since its last report. A login service from before this was added gets nothing, and the world logs that once.

## Enabling it

It needs the [account portal](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md>), where players are asked, and the [developer portal](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md>), where people register their software. Then:

```yaml
playerdata:
  enable: true
  http_listen_address: 127.0.0.1
  http_listen_port: 8087

developer:
  apis:
    playerdata:
      url: https://players.example.com   # where software reaches this API
```

It uses the central database (the `database:` block shared with `login`), so with the SQLite backend it has to run where that file is.

If there is a proxy in front of it, name it in `playerdata.trusted_proxies`, as for [the hiscores API](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md#behind-a-reverse-proxy>): `playerdata.backstop_rate` goes by the caller's address, and without it all callers have the proxy's. Replies carry `Cache-Control: private, no-store`: a cache that keeps them anyway would show one player's history to another player's app.

| Setting | Default |  |
| --- | --- | --- |
| `playerdata.profile` | `main` | The game profile that is read when a request names none. |
| `playerdata.backstop_rate` | `600` | Requests a minute from one address (with IPv6, one `/64`) with tokens that have not been seen before. An app has a new token for each of its players every hour. `0` means no limit. |
| `developer.apis.playerdata.per_minute` | `120` | Requests a minute an app starts with, for all of its players together. |

## Deciding about an app

A request for access waits on the developer portal's [administration page](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md#administration>), marked as being about a player's own data. The app's team says what it does with the data, what it keeps of a player and for how long. Before you approve one:

- **Look at its name and website.** Players decide by them, so they must not pass for you or for somebody else. The team can change both later; the audit log then says to what (`developer.app_update`), and you can pause the app.
- **Ask what is unclear.** Decline with a question as the answer; the team can send the request again.
- **Know that you cannot take back what an app has seen.** Pausing it, or a player disconnecting it, ends what it can still ask for.

The app's page shows how many characters it can see, never which ones.

## Using it

The developer portal has the reference, with every command to try. In short, this is OAuth 2.0's authorization code grant with PKCE, which OAuth libraries do by themselves; they find the addresses at `/.well-known/oauth-authorization-server` on the account portal.

|  | Good for |
| --- | --- |
| The code that the player brings back | One minute, once |
| The access token, sent with every request | One hour, for that one character |
| The refresh token, which gets the next access token | Until the player or the app ends it, or 90 days without use |

```bash
# Which character it is about.
curl -H "Authorization: Bearer $TOKEN" https://players.example.com/v1/player

# What it gained this month, by the day.
curl -H "Authorization: Bearer $TOKEN" \
  "https://players.example.com/v1/player/experience?interval=Day&from=2026-12-01T00:00:00Z"
```

- **An app needs a server of its own** that can keep a secret. One that is only a web page or a program on the player's computer cannot use this.
- The address that players come back to has to be entered on the app's page, up to ten for each environment, and has to begin with `https://`. For testing, `http://localhost` will do.
- An app that a player disconnects from its own side should say so with `/oidc/revoke`; it then disappears from the player's settings as well.
- The contract is an OpenAPI document, served by the module at `/v1/openapi.yaml` to everybody. How you stop offering the API is described under [Ending an API](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md#ending-an-api>).

### The test environment

The same is served under `/test`. Everything works as in production, the page in the account portal included, but the characters to pick from are [made up](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md#the-test-environment>) and the same on every server. Every app may use it, without asking, with the credentials it has for testing.

## What is on record

That a player connected or disconnected an app is in the account portal's audit log (`app.connect`, `app.disconnect`), and that a team entered or removed an address (`developer.address_add`, `developer.address_delete`).

With telemetry on, `goscape.api.requests` counts the requests under the name `playerdata`: see [Operations](<https://goscape.github.io/goscape/rev-245.2/admin/operations/index.md#metrics>).

## On Kubernetes

`goscape.playerdata.enabled=true` and `goscape.developer.apis.playerdata.url`, on a release that runs the developer portal. `gateway.routes.playerdata` publishes it on the host name of that address. See the bullet in [Deployment scenarios](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#4-kubernetes-with-the-helm-chart>).
