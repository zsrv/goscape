# The event feed

`feed` tells other people's software what happens in your game, as it happens: today, that a player has reached a new level, and that a player was deleted. A clan's chat bot can congratulate its members with it, and a fan site can show the latest levels. It is a **goscape extension** with no equivalent in upstream Engine-TS.

It is about everybody and in public. What one player gained over time is not in it: that is [their own](<https://goscape.github.io/goscape/rev-245.2/admin/player-data/index.md>), for software they let see it.

It is not the server's telemetry. It has no connection to Kafka or to the `telemetry` module, and works without them.

## What is in it

| Event | Says | When |
| --- | --- | --- |
| `LevelUp` | Which player, which skill, the level before and after, the total level, and the world's profile | Within a second or two of it happening. Levels below 15 are left out, as on the hiscores. |
| `PlayerRenamed` | The id of a player who was [renamed](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#renaming-a-character>), and the new name. Not what the old one was. | Within a second or two |
| `PlayerDeleted` | The id of a player who is gone for good, without a name | At some moment in the three days after the deletion |

A player is named by the same id and name as in the [Hiscores API](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md#how-players-are-named>). An event never says where somebody is, what script or command was behind it, or which characters belong to one person. The last is why a deletion is told late: characters that are deleted together would otherwise show up together.

**Never in it:** characters with a staff level above 1, characters that are banned, levels that were given with a command, and characters whose owner keeps them out. Nothing tells whoever reads the feed that somebody is left out. A ban takes effect at once, for what was in the feed before as well.

> [!NOTE]
>
> **It shows when somebody is playing**
>
> The hiscores show a level after the player has logged out; the feed shows it at once, with the time. That is the point of it, and the reason why [an administrator approves each app](<#who-gets-access>) unless you say otherwise.

### A player's choice

Every character is in the feed until its owner takes it out, in the account portal under *Settings*, "Your characters in the event feed". That also removes what the feed has about the character. The list is only shown while there is a feed, or while one of the characters is kept out.

## Enabling it

Every request needs a token, so the feed needs the [developer portal](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md>), where people register their software, and the account portal behind that. Then:

```yaml
feed:
  enable: true
  http_listen_address: 127.0.0.1
  http_listen_port: 8086

developer:
  apis:
    feed:
      url: https://feed.example.com   # where software reaches the feed
```

It reads the central database (the `database:` block shared with `login`), so with the SQLite backend it has to run where that file is.

There is nothing to switch on in the worlds. A world reports to the login service it already uses, and the login service writes the event to the database. It does so **only while a feed is served** from that database, so what happened before you first switched it on is not in it. After you switch it off, events go on being written for another seven days, so that a pause for maintenance leaves no gap.

A world never waits for the feed. If the login service is away, a world keeps its last 1,000 reports and sends them later; beyond that the oldest are lost, and the world's log says how many. A login service from before the feed was added gets nothing, and the world logs that once.

### Behind a reverse proxy

A stream is an answer that does not end. It has something in it at least every 15 seconds, which suits a proxy that closes silent connections after a minute, as nginx does by default. Two things to look at:

- **Do not hold the answer back.** The feed asks nginx for that by itself (`X-Accel-Buffering: no`). Switch buffering and compression off for this host in other proxies.
- **Do not limit how long an answer may take.** Envoy's route `timeout`, for example, has to be `0s` here. The Helm chart's route says so.

Name the proxy in `feed.trusted_proxies`, as for [the hiscores API](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md#behind-a-reverse-proxy>): `feed.backstop_rate` goes by the caller's address, and without it all callers have the proxy's.

## Who gets access

| Setting | Default |  |
| --- | --- | --- |
| `developer.apis.feed.approval` | `review` | `review`: people say what their app does, and an administrator decides on the portal's `/admin` page. `automatic`: whoever asks has it. |
| `developer.apis.feed.per_minute` | `60` | Requests a minute an app starts with. Opening a stream is one, however long it lasts. |

Everything else about access is as for any API in the [developer portal](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md#access-to-an-api>). Pausing an app, deleting its secret or disabling its owner's account also ends the streams it has open, within about twenty seconds.

## Limits

| Setting | Default | What it limits |
| --- | --- | --- |
| `feed.streams_per_app` | `3` | Streams one app may have open, in each environment. One is enough for everything there is. |
| `feed.max_streams` | `1000` | Streams this process serves in all. |
| `feed.shared_app_rate` | `600` | Requests a minute of all apps together that no administrator has decided on. It matters with `automatic` only. |
| `feed.backstop_rate` | `120` | Requests a minute from one address (with IPv6, one `/64`) with tokens that are not known. |

`0` means no limit. Each process counts for itself.

A stream costs little: the module looks for new events once a second for all streams together, and none of them holds a database connection.

## Using it

The developer portal has the reference, with commands to try. In short, there are two ways to read the same events, and [webhooks](<#webhooks>) to have them sent:

```bash
# A page at a time. Ask again with nextCursor for what is new since.
curl -H "Authorization: Bearer $TOKEN" "https://feed.example.com/v1/events?limit=100"

# As they happen, until you press Ctrl and C.
curl -N -H "Authorization: Bearer $TOKEN" https://feed.example.com/v1/events/stream
```

The stream is in the format of [Server-Sent Events](<https://html.spec.whatwg.org/multipage/server-sent-events.html>):

```text
id: 48214
data: {"id":"48214","type":"LevelUp","time":"2026-12-28T12:00:00.25Z","player":{"id":"6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41","name":"Zezima"},"levelUp":{"profile":"main","skill":"mining","level":60,"previousLevel":59,"totalLevel":812}}
```

Whoever is cut off connects again with the last `id` in the header `Last-Event-ID`, which most libraries do by themselves, and gets everything since. Events are kept for **seven days**; software that was away for longer gets `CursorExpired` and starts afresh.

The contract is an OpenAPI document, served by the module at `/v1/openapi.yaml` to everybody. Events can be given new fields, and there will be new types, which software has to ignore if it does not know them; what is there already does not change. How you stop offering the feed is described under [Ending an API](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md#ending-an-api>).

### The test environment

The same is served under `/test`, with made-up events, for software to be tried out: one every five seconds, about the [made-up players of the hiscores](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md#the-test-environment>). Every app may use it, without asking, with the credentials it has for testing.

## Webhooks

A webhook turns it around: software does not ask for the events, they are sent to it. Its team sets one up on the app's page in the developer portal, with the address of their software and the events they want. That suits software that runs only when something happens, and whoever does not want to keep a connection open.

```yaml
feed:
  enable: true
  webhooks:
    enable: true
```

It is off by default, because **your server then makes requests to addresses that other people chose**. Once the feed runs with it, the developer portal offers webhooks by itself. A team can have three for each app and environment, and each is sent what a request of the app's would get: nothing in production without access to the feed, nothing while the app is paused, and made-up events in the test environment, where a webhook turns itself off after a day.

### Where requests go

The feed connects over HTTPS only, to port 443 or one from 1024 on, and only to addresses **on the public internet that are not this machine's own**. It looks at the address each time it connects, so a name that leads into your network is refused, also if it did not when the webhook was set up. It follows no redirects, and shows nobody what the other side answered beyond the status.

- **Let it out.** The process needs a direct way to the internet. It never uses a proxy, not even one named in `HTTPS_PROXY`: a proxy would connect to addresses that the feed cannot see.
- **Neighbours with public addresses** look like the rest of the internet to it. If your other machines have such addresses and trust this one, keep it from them with a firewall.
- `feed.webhooks.allow_networks` lists networks (CIDRs) that may be sent to although they are not public, for software of your own. Everybody who can use the developer portal can then have requests sent there.

Nothing is delivered before the address has **passed a check**: it has to answer a challenge, which takes the webhook's secret. So nobody can have events sent to somebody who has not asked for them.

### What a team has to do

Webhooks follow the [Standard Webhooks](<https://www.standardwebhooks.com>) specification, for which there are libraries in most languages. Every delivery is signed with a secret that the team is shown once, and is JSON with up to 100 events, as the list has them:

```text
POST /goscape HTTP/1.1
Host: app.example.com
Content-Type: application/json
webhook-id: 0f6c1a52-7d0e-4c1b-8a52-9b8f8a2f4c11-48213-48215
webhook-timestamp: 1798545600
webhook-signature: v1,1WwvVpZr4Ddg8k1xZl2lJkbd8mPzq5g0r7w3Q2x9y0E=

{"events":[…],"nextCursor":"48215"}
```

The software checks the signature, leaves out what it has had before, and answers with a status from 200 to 299 within 15 seconds. The API's page in the developer portal has all of it, the answer to the check included.

### When a delivery fails

The same one is sent again after 5 seconds, 30 seconds, 2, 10 and 30 minutes, and from then on every hour. Nothing new is sent before it has arrived, so events come in their order and none is left out; one can come twice. After **three days** without success the webhook is turned off, and at once if the software answers with `410`. Turned on again it goes on where it was, as long as that is not more than the feed's seven days ago.

The webhook's page shows what went wrong last and when the next attempt is due. The portal mails nobody, so teams have to look. Administrators see an app's webhooks on its page under `/admin`.

### Good to know

- **The secrets are in the database as they are**, not as hashes: signing takes the secret itself. Whoever gets hold of the database or a backup could pass for your server to the teams' software. They could do nothing on your server with them. A team can replace a secret at any time; the one before signs as well for 24 hours.
- **Several processes** can run the feed on one database. One of them sends, and another takes over some ten seconds after it stops, or half a minute after it is suddenly gone.
- **A player's choice** and a ban hold for webhooks too, from the next delivery on. Software keeps what it has been sent.
- After you switch it off, webhooks keep their place. The portal stops offering them an hour later.

## Metrics

With telemetry on, `goscape.api.requests` counts the feed's requests, and `goscape.api.streams` says how many streams are open and `goscape.api.deliveries` how many deliveries to webhooks arrived or failed: see [Operations](<https://goscape.github.io/goscape/rev-245.2/admin/operations/index.md#metrics>).

## On Kubernetes

`goscape.feed.enabled=true` and `goscape.developer.apis.feed.url`, on a release that runs the developer portal. `gateway.routes.feed` publishes it on the host name of that address, and `goscape.feed.webhooks=true` sends to webhooks. See the bullet in [Deployment scenarios](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#4-kubernetes-with-the-helm-chart>).
