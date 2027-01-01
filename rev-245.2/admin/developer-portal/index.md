# The developer portal

`developer` is the site on which people register the software they write for your server's APIs. It is a **goscape extension** with no equivalent in upstream Engine-TS. People log in with the account they play with, at the [account portal](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md>); there is no separate developer account.

What they get out of it: a description of each API with commands to try, access to it for their software with a limit of its own, a test environment with made-up players, and a page that shows how much their software asks for. There are three APIs:

- the [Hiscores API](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md>), which can also be used without any of this, up to a lower limit for each address,
- [the event feed](<https://goscape.github.io/goscape/rev-245.2/admin/event-feed/index.md>), and
- [Player data](<https://goscape.github.io/goscape/rev-245.2/admin/player-data/index.md>), which takes the player's consent as well.

## Enabling it

It needs the account portal, and a host name of its own under the same domain:

```yaml
account:
  enable: true
  public_url: https://account.example.com
  website:
    origins: ["https://developers.example.com"]   # the developer portal's public_url
  session:
    cookie_domain: example.com                    # the domain both are under

developer:
  enable: true
  public_url: https://developers.example.com
  http_listen_address: 127.0.0.1
  http_listen_port: 8085
  portal:
    url: https://account.example.com              # the account portal's public_url
    internal_url: http://127.0.0.1:8081           # optional: how this process reaches it
  apis:
    hiscores:
      url: https://api.example.com                # where software reaches the hiscores API
    feed:
      url: https://feed.example.com               # and the event feed, if you run one
    playerdata:
      url: https://players.example.com            # and the player data API
```

If you also run [the game's website](<https://goscape.github.io/goscape/rev-245.2/admin/website/index.md>), name both in `origins`. A process that runs the account portal and the developer portal says in the log at startup when one of these settings is missing.

It reads and writes the central database (the `database:` block shared with `login`), so with the SQLite backend it has to run where that file is. It is meant to face the internet, behind a reverse proxy that terminates TLS; list that proxy in `developer.trusted_proxies`, as for [the website](<https://goscape.github.io/goscape/rev-245.2/admin/website/index.md#enabling-it>).

An API is offered once you say where software reaches it. Give what comes before `/v1`; a path is fine. The portal cannot know this by itself, as the API may run elsewhere and behind a gateway. Without an address, people can register software and nothing more, and the pages say so.

When the account portal does not answer, nobody can use the developer portal: it answers `503` until it does.

## Who can use it

Anybody with an account that has

- a **verified email address**, and
- **two-factor login with an authenticator app**. A code by mail is not enough here, as it is not for staff characters ([why](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#two-factor-login>)).

Whoever lacks one of them is told which, with a link to where to set it up.

## Teams

Teams own the apps. Everybody has a **personal team**, for apps they look after alone. To work with others, somebody creates a team and invites them.

| Role | Can |
| --- | --- |
| Member | See the team, register and edit its apps, create and delete their secrets, leave. |
| Lead | That, and invite and remove people, change roles, rename the team, delete apps and the team. |

- An **invitation is a link** that lets one person in, and is good for seven days. The portal mails nobody: the lead sends the link. It asks the person before they join, and tells them under which name the team will see them.
- People are shown by the [name they picked](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md>) for use outside the game, or as "No name picked". Nobody sees an email address.
- A team always has a lead: the last one cannot leave or step down.
- When a lead stops being one, the invitations they made stop working.
- **Whoever leaves a team may still know the secrets of its apps.** Replace those they had.

## Apps and their credentials

An app has a **client ID** for testing and another for production, and up to **two secrets** for each. Two is what it takes to change a secret without stopping the software: create the second, switch over to it, delete the first.

A secret is shown once, when it is created. The database keeps a hash of it and its last four characters, by which people tell two of them apart. The app's page says on which day each was last used.

The software exchanges its client ID and a secret for a **token**, at the account portal, and sends the token to the API:

```bash
curl -u "$CLIENT_ID:$CLIENT_SECRET" -d grant_type=client_credentials \
  https://account.example.com/oidc/token

curl -H "Authorization: Bearer $TOKEN" \
  https://api.example.com/test/v1/players/Tester%20001
```

This is OAuth 2.0's client credentials grant, which most HTTP libraries know. A token is good for an hour. `/oidc/token` is there whether or not you have set up [single sign-on](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>); there is nothing to switch on.

That token is the app's own. For what is a player's, the app gets a token for each player who agrees, by OAuth 2.0's authorization code grant. The app's page then also has the **addresses that players come back to**: the software can send people nowhere else afterwards. See [Player data](<https://goscape.github.io/goscape/rev-245.2/admin/player-data/index.md#using-it>).

An app can also have **webhooks**, with which the event feed is sent to it. They have a secret of their own, which is shown once too. They are there when you have [switched them on](<https://goscape.github.io/goscape/rev-245.2/admin/event-feed/index.md#webhooks>).

## Access to an API

|  | Test | Production |
| --- | --- | --- |
| Data | Made-up players, the same on every server | Your game's |
| Who may use it | Every app | Apps that have been given access |
| Limit | 60 requests a minute | `per_minute`, or what an administrator sets |

You choose how an app gets access in production, for each API:

| Setting | Default |  |
| --- | --- | --- |
| `developer.apis.hiscores.approval` | `automatic` | `automatic`: somebody presses *Get access* and has it. `review`: they say what their app does, and an administrator decides. |
| `developer.apis.hiscores.per_minute` | `600` | The limit an app starts with. Changing it leaves the apps that have access as they are. |
| `developer.apis.feed.approval` | `review` | The same for the event feed. |
| `developer.apis.feed.per_minute` | `60` | The same. A stream is one request, however long it lasts. |
| `developer.apis.playerdata.approval` | `review` | Cannot be changed: the server does not start with `automatic`. |
| `developer.apis.playerdata.per_minute` | `120` | The same, for all players of an app together. |

The hiscores are public, so `automatic` gives nothing away; it only decides who can ask quickly. What bounds it is [`hiscore.shared_app_rate`](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md#limits>), a limit for all apps together that nobody has reviewed, because anybody can register several.

The feed shows when somebody is playing, so there an administrator looks at each app first unless you say otherwise. Player data is private, and there is no saying otherwise; [what to look at](<https://goscape.github.io/goscape/rev-245.2/admin/player-data/index.md#deciding-about-an-app>) is on its page.

A **higher limit** is always for an administrator to decide. The team asks for it on the app's page and says what for; the answer appears there. The portal mails nobody, so look at the administration page now and then.

## Usage

Each app has a page with its requests of the last 30 days, by day (UTC) and API: how many were answered, and how many were over the limit and turned away, in production and in test. It is about a minute behind. Usage is kept for 90 days.

## Administration

The account portal's [administrators](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md>) have one more page here, `/admin`, linked from their front page with the number of requests that wait for an answer. For everybody else it does not exist. They can

- **approve or decline requests.** They can give another limit than was asked for, and have to say why when they decline.
- **find an app** by its name or client ID. The list starts with those that asked for the most in the last seven days.
- **set an app's limit.** It then no longer counts towards the limit all apps share.
- **pause an app**, with a reason its team is shown. Its requests are refused, in test and production, and its webhooks get nothing, until the pause is ended. Nothing is deleted.
- **end an API**: see [below](<#ending-an-api>).

All of these work within about ten seconds, for tokens that are already given out too, and so does deleting a secret.

To stop a *person* rather than an app, disable their account in the account portal: an app stops when nobody in its team has an account that is in use.

## Ending an API

Software breaks when an API it uses goes away. When you want to stop offering one, or a later goscape brings a new version of it and you want to be rid of the old, end it here instead of switching it off. `/admin` lists the APIs, and the page of each shows which apps have access and how much each asked for in the last seven days.

1. **Deprecate it.** You choose the day it ends on, at least 30 days ahead (the form proposes 90), and say what to use instead. You confirm by typing the API's name and version, such as `hiscores v1`. From then on

   - apps that have access go on as before, and can still ask for a higher limit;
   - no other app gets access, and requests for it that wait for an answer are declined, with the reason (but see [two versions](<#two-versions-of-an-api>));
   - the portal marks the API as "(Deprecated, ends …)", and every reply of the API says so too, in the headers `Deprecation`, `Sunset` and `Link`.
2. **On that day it ends**, at 00:00 UTC. Every request is answered with `410` and the code `VersionRetired`, in production and in test, with a token and without. Streams end and webhooks get nothing more. The API's page still counts who asks: those apps have not noticed.
3. **Retire it**, once it has answered nothing for seven days. This deletes the apps' access to it, their webhooks if it is the event feed, and what players agreed to if it is player data. Its page in the portal stays, marked "(Retired)", and says what to use instead, for as long as its address is in `developer.apis`. You can switch off its module then: without it, nothing answers at the address, not even `410`.

|  | Can it be undone? |
| --- | --- |
| Deprecating | No. You can put the end off, by up to two years from today at a time. |
| The day | It can be put off, never brought forward: people have planned by it. |
| The end | Yes, until you retire it. Give it a later day, and it answers again within seconds, with everybody's access as it was. |
| Retiring | No. |

### Two versions of an API

No API has a second version yet. Once one has, the two are offered beside each other, until you end the first:

- **Access is to both.** An app that has it to version 1 has it to version 2 as well, with the same credentials and limit, and its team need not ask. The app's page in the portal lists the versions its access opens. Each version counts the limit by itself, so an app that is moving over can use it twice.
- **After you deprecate version 1**, new apps still get access, but to version 2 only. Requests that wait for an answer are not declined.
- **The administrators' page of a version counts what was asked of that version**, so you see who still uses it. An app that has used version 2 in the last seven days, and version 1 not at all, is marked "(has moved on)". Its team gets no more mail about the end.
- **Retiring version 1** leaves access, requests and what players agreed to as they are. Only the webhooks of version 1 are deleted. Leave the module running: it serves version 2.
- **What players agreed to** is good for version 2 too. A version that shows more of a player than the one before comes with a permission of its own: you decide again which apps get it, and each player is asked again.

### Who hears of it

**The leads** of the teams whose apps have access get a mail when it is announced, 30 days before the end, 7 days before, on the day, and when you put the end off. Each step is mailed once, within the hour. The account portal sends these, so it needs [`account.smtp`](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md>), without which they are only written to its log. Members who are not leads see it on the portal's front page.

**Whoever uses the hiscores without a token is not known**, and gets no mail. They have the headers and, in the end, the `410`.

## Limits

| Setting | Default | What it limits |
| --- | --- | --- |
| `developer.limits.teams_per_person` | `5` | Teams one person can lead before they can create no more. The personal team does not count. |
| `developer.limits.apps_per_team` | `10` | Apps one team can have. |
| `developer.limits.members_per_team` | `25` | People one team can have, open invitations included. |
| `developer.request_limit` | `120` | Pages one address (with IPv6, one `/64`) may ask for in a minute; `0` for no limit. |

Lowering one takes nothing away from a team that has more already.

## What is on record

Everything done here is in the account portal's audit log, with who did it: actions that begin with `developer.`, about `developer_team:<id>` or `developer_app:<id>`. A secret is named by its id there, never by itself, and so is a webhook, whose address is noted once, when it is set up. The steps by which an API ends are `developer.api_deprecate`, `developer.api_ending` and `developer.api_retire`, about `developer_api:<name and version>`.

## When an account is deleted

The personal team is deleted with its owner's account, and its apps with it. In a team with others the apps stay, without the name of whoever made them. If that leaves the team without a lead, the person who has been in it longest becomes one, within an hour. A team with nobody left is deleted.

## On Kubernetes

`goscape.developer.enabled=true` and `goscape.developer.publicUrl`, on a release that runs the account portal, and `goscape.developer.apis.hiscores.url` to offer the hiscores API; `goscape.developer.apis.feed.url` offers the event feed and `goscape.developer.apis.playerdata.url` the player data API. See the bullet in [Deployment scenarios](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#4-kubernetes-with-the-helm-chart>).
