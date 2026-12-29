# The event feed

`feed` tells other people's software what happens in your game, as it happens:
today, that a player has reached a new level, and that a player was deleted. A
clan's chat bot can congratulate its members with it, and a fan site can show the
latest levels. It is a **goscape extension** with no equivalent in upstream
Engine-TS.

It is about everybody and in public. What one player gained over time is not in
it: that is [their own](player-data.md), for software they let see it.

It is not the server's telemetry. It has no connection to Kafka or to the
`telemetry` module, and works without them.

## What is in it

| Event | Says | When |
|---|---|---|
| `LevelUp` | Which player, which skill, the level before and after, the total level, and the world's profile | Within a second or two of it happening. Levels below 15 are left out, as on the hiscores. |
| `PlayerDeleted` | The id of a player who is gone for good, without a name | At some moment in the three days after the deletion |

A player is named by the same id and name as in the
[Hiscores API](hiscores-api.md#how-players-are-named). An event never says where
somebody is, what script or command was behind it, or which characters belong to
one person. The last is why a deletion is told late: characters that are deleted
together would otherwise show up together.

**Never in it:** characters with a staff level above 1, characters that are banned,
levels that were given with a command, and characters whose owner keeps them out.
Nothing tells whoever reads the feed that somebody is left out. A ban takes
effect at once, for what was in the feed before as well.

!!! info "It shows when somebody is playing"
    The hiscores show a level after the player has logged out; the feed shows it
    at once, with the time. That is the point of it, and the reason why
    [an administrator approves each app](#who-gets-access) unless you say
    otherwise.

### A player's choice

Every character is in the feed until its owner takes it out, in the account
portal under *Settings*, "Your characters in the event feed". That also removes
what the feed has about the character. The list is only shown while there is a
feed, or while one of the characters is kept out.

## Enabling it

Every request needs a token, so the feed needs the
[developer portal](developer-portal.md), where people register their software, and
the account portal behind that. Then:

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

It reads the central database (the `database:` block shared with `login`), so
with the SQLite backend it has to run where that file is.

There is nothing to switch on in the worlds. A world reports to the login service
it already uses, and the login service writes the event to the database. It does so
**only while a feed is served** from that database, so what happened before you
first switched it on is not in it. After you switch it off, events go on being
written for another seven days, so that a pause for maintenance leaves no gap.

A world never waits for the feed. If the login service is away, a world keeps its
last 1,000 reports and sends them later; beyond that the oldest are lost, and the
world's log says how many. A login service from before the feed was added gets
nothing, and the world logs that once.

### Behind a reverse proxy

A stream is an answer that does not end. It has something in it at least every 15
seconds, which suits a proxy that closes silent connections after a minute, as
nginx does by default. Two things to look at:

- **Do not hold the answer back.** The feed asks nginx for that by itself
  (`X-Accel-Buffering: no`). Switch buffering and compression off for this host in
  other proxies.
- **Do not limit how long an answer may take.** Envoy's route `timeout`, for
  example, has to be `0s` here.

If the proxy passes on the caller's address in an unusual header, name it in
`feed.log_source_ips_header`, as for the hiscores API.

## Who gets access

| Setting | Default | |
|---|---|---|
| `developer.apis.feed.approval` | `review` | `review`: people say what their app does, and an administrator decides on the portal's `/admin` page. `automatic`: whoever asks has it. |
| `developer.apis.feed.per_minute` | `60` | Requests a minute an app starts with. Opening a stream is one, however long it lasts. |

Everything else about access is as for any API in the
[developer portal](developer-portal.md#access-to-an-api). Pausing an app, deleting
its secret or disabling its owner's account also ends the streams it has open,
within about twenty seconds.

## Limits

| Setting | Default | What it limits |
|---|---|---|
| `feed.streams_per_app` | `3` | Streams one app may have open, in each environment. One is enough for everything there is. |
| `feed.max_streams` | `1000` | Streams this process serves in all. |
| `feed.shared_app_rate` | `600` | Requests a minute of all apps together that no administrator has decided on. It matters with `automatic` only. |
| `feed.backstop_rate` | `120` | Requests a minute from one address with tokens that are not known. |

`0` means no limit. Each process counts for itself.

A stream costs little: the module looks for new events once a second for all
streams together, and none of them holds a database connection.

## Using it

The developer portal has the reference, with commands to try. In short, there are
two ways to read the same events:

```bash
# A page at a time. Ask again with nextCursor for what is new since.
curl -H "Authorization: Bearer $TOKEN" "https://feed.example.com/v1/events?limit=100"

# As they happen, until you press Ctrl and C.
curl -N -H "Authorization: Bearer $TOKEN" https://feed.example.com/v1/events/stream
```

The stream is in the format of
[Server-Sent Events](https://html.spec.whatwg.org/multipage/server-sent-events.html):

```text
id: 48214
data: {"id":"48214","type":"LevelUp","time":"2026-12-28T12:00:00.25Z","player":{"id":"6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41","name":"Zezima"},"levelUp":{"profile":"main","skill":"mining","level":60,"previousLevel":59,"totalLevel":812}}
```

Whoever is cut off connects again with the last `id` in the header
`Last-Event-ID`, which most libraries do by themselves, and gets everything since.
Events are kept for **seven days**; software that was away for longer gets
`CursorExpired` and starts afresh.

The contract is an OpenAPI document, served by the module at `/v1/openapi.yaml`
to everybody. Events can be given new fields, and there will be new types, which
software has to ignore if it does not know them; what is there already does not
change.

### The test environment

The same is served under `/test`, with made-up events, for software to be tried
out: one every five seconds, about the
[made-up players of the hiscores](hiscores-api.md#the-test-environment). Every app
may use it, without asking, with the credentials it has for testing.

## Metrics

With telemetry on, `goscape.api.requests` counts the feed's requests, and
`goscape.api.streams` says how many streams are open: see
[Operations](operations.md#metrics).

## On Kubernetes

`goscape.feed.enabled=true` and `goscape.developer.apis.feed.url`, on a release
that runs the developer portal. `feedIngress` publishes it on a host name of its
own. See the bullet in
[Deployment scenarios](deployment.md#4-kubernetes-with-the-helm-chart).
