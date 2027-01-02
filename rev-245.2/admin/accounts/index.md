# Accounts and the portal

`account` is the module that gives a person **one account** for everything: the website they register and manage it on (the *portal*), the game, and the game website that shares the portal's login. It is a **goscape extension** with no equivalent in upstream Engine-TS, where the only account is the row a first game login creates. This page covers turning it on, routing game logins through it, who may create characters, what protects an account's password, and how a website shares the login. Logging in to a forum or a wiki with the account is on a [page of its own](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>).

## What an account is

A portal account is a person: an email address, a password, and optionally two-factor login. It owns **characters** — the names that log in to the game, up to `account.character_limit` of them.

- **One password.** With game login routed through the portal (below), a character logs in with its own name and *the account's* password. There is no second password to keep.
- **Bans, mutes and staff level belong to the character**, not to the account. A ban earned on one character does not touch the owner's other characters, and a staff character's rights do not carry over to the same person's ordinary characters. A staff character does need its account to have [two-factor login](<#staff-characters-need-two-factor-login>).
- **The account-wide control is disabling the account** (the portal's admin page, or `goscape-cli account disable`). No character of a disabled account can log in, and those that are in the game are logged out ([when the portal is told where the friends service is](<#changing-the-password-or-disabling-the-account-logs-characters-out>)).
- **It goes by the name of one of its characters** outside the game: on the game website, and in [other software](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>) that shares the login. The owner picks which, under *Settings*. No other name can be picked, so nobody can call themselves what somebody else is called in the game.
- **A character can be [renamed](<#renaming-a-character>)**, by an administrator unless you let owners do it too, and stays the same character.

## Enabling it

The module ships disabled, and it cannot run on defaults alone: `public_url` has no sensible default and the module refuses to start without it. (The same goes for the `website` and `developer` modules.)

```yaml
account:
  enable: true
  public_url: https://account.example.com   # no trailing slash
  http_listen_address: 127.0.0.1
  http_listen_port: 8081
  admin_token: "${ACCOUNT_ADMIN_TOKEN}"      # with --config.expand-env
  smtp:
    host: smtp.example.com
    from: accounts@example.com
```

`public_url` is the address players actually reach: it is the base of every mailed link and of the OAuth redirect. The module needs the **central database** (the `database:` block shared with `login`, `friends` and `hiscore`); its tables are created and upgraded on start. `smtp.from` is an address, or a name with one (`Example <accounts@example.com>`), and `smtp.tls: starttls` insists on encryption, which is otherwise used where the relay offers it. Without `smtp.host` no mail is sent and the links are written to the log instead, which is enough for a development server and nothing more.

The portal opens two listeners — the website (HTTP, `8081`) and `AccountService` (gRPC, `2006`). The website is public; **the gRPC port is internal only**. See [Network surfaces and ports](<https://goscape.github.io/goscape/rev-245.2/admin/index.md#network-surfaces-and-ports>).

The first admin is made from the command line, once that person has registered:

```bash
GOSCAPE_ACCOUNT_TOKEN=... goscape-cli account bootstrap-admin someone@example.com
```

`goscape-cli account --help` lists the rest (search, show, approve, disable, reset a password, unlink an identity). Every one of them needs `account.admin_token`; with the token empty, every admin call is refused.

On Kubernetes the chart renders all of this from `goscape.account.*` — see [the portal bullet in Deployment scenarios](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#4-kubernetes-with-the-helm-chart>).

## Routing game logins through the portal

The portal running does not change how the game logs players in. That is a second, separate switch:

```yaml
login:
  auth_mode: account
  account_grpc_address: 127.0.0.1:2006
  auto_register: false      # required: accounts are made on the portal now
```

With it, a game login is checked by the portal: the client sends a character name and a password, and the password is the owning account's (case-sensitive, unlike the default mode). An account has to have verified its email address before any of its characters can log in. The default, `auth_mode: local`, is the upstream behaviour and is untouched by everything on this page.

> [!WARNING]
>
> **Pick one mode for a live server**
>
> Characters created by first login under `local` are not portal characters, and there is no flow for claiming them into an account. Decide before players arrive.

## Who may create characters

Something has to stand between a script and an unlimited number of characters. `account.gate.providers` says what does, and any one of them is enough:

```yaml
account:
  gate:
    providers: [email, discord]    # the default
```

- **`email`**: the account's verified address. One mailbox vouches for one account; `some.one+game@…` is the same mailbox as `some.one@…`. An address at a provider of throwaway mailboxes vouches for none.
- **`discord`**: a linked Discord account, each good for one account, ever. It needs `account.providers.discord`; without it, the default comes down to `email`.

An admin can approve an account by hand whatever the setting is. Nobody needs Discord with the default. To ask for it as before, set `providers: [discord]`.

The list of throwaway-mail providers is built in and has several thousand entries. Correct it with bare domains; each covers what is below it too:

```yaml
account:
  disposable_email:
    extra: [mailbox-of-the-day.example]    # also throwaway
    allow: [students.example.edu]          # not throwaway, whatever the list says
```

## What protects an account's password

One password opening both the website and the game makes that password worth more, so several things guard it. All of them act only on accounts — a server on `auth_mode: local` sees none of them.

### Passwords that are refused

A password is 8 to 20 characters the game client can type. A new one — at registration, on a change, on a reset — is also refused when it is one of the first somebody would try: a common word however it is decorated (`Password1!`, `p@ssw0rd`), a run of keys (`qwerty123`, `12345678`), something short repeated, or a word known of that very account: its email address, the name of one of its characters, the name of the site. No particular mix of letters, digits and signs is asked for; two or three short unrelated words make a good password.

The list is short and built in. It is meant to work together with the limit below, which leaves a guesser only a handful of tries, and it is not a check against leaked passwords. There is nothing to configure. **Passwords that are already set keep working**, whatever they are, until their owner changes them.

### A limit on guessing

After `account.login_throttle.threshold` wrong passwords in a row (default 5), further attempts are refused **without the password being looked at** until a wait is over: `base_delay` (30s) after the fifth, doubling with each further wrong one, up to `max_delay` (15m). The right password ends the run; so does `reset_after` (24h) without an attempt, and so does a password reset by mailed link.

The count is **per account and covers the website and the game together**, so it cannot be dodged by switching between the two or by spreading guesses over many addresses. Attempts from a network the account has logged in from before are counted apart from all others, so somebody guessing from elsewhere cannot lock the owner out at home. What "the same network" means is `account.network` (an IPv4 `/24` or an IPv6 `/64` by default).

While an account waits, the website answers `429` and the game client shows "Login attempts exceeded." The owner is mailed once per run and the audit log gets one `login.throttled` row. `threshold: 0` turns the limit off.

### Two-factor login

An owner can have the website ask for a code as well as the password, under *Settings*. There are two kinds:

- **An authenticator app**, with recovery codes for the day the phone is lost.
- **A code by mail**, for people without such an app. It needs `smtp.host`. It stops somebody who has the password and not the mailbox, which is what a guessed or reused password is. It does nothing against somebody who reads the mailbox, because the mailbox also resets the password.

Where two-factor login is **required** — for staff characters, for admins with `account.two_factor.admin_required`, and for the [developer portal](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md>) — it means the app.

### Mail about the account

The owner is mailed when somebody logs in to the website or the game from a network the account has not been used from before, and after every change to how the account is got into: the password, two-factor login, recovery codes, linked identities. They are also mailed when somebody gives the right password and then a wrong code: at once from a network the account has not been used from, and after the fifth wrong code from one that it has. The mail says when and from what address, and what to do if it was somebody else. There is nothing to configure.

### Registering somebody else's address

An address can be typed by anybody, so an account is worth nothing until its address is verified. If one that is not verified is registered again with another password, the first password and every link that was mailed before stop working, and the new mail asks its reader to choose the password. So whoever reads the mailbox has the account, and not whoever was first.

### A second factor for game logins: the place

The game client can send a name and a password and nothing else — there is nowhere to type a code. So the account's owner approves the **place** a game login comes from instead. A login from an approved network goes through on the password; a login from anywhere else is refused, kept on record, and the owner is told. The client shows "Login server rejected session. Please try again." — which is what the player does once the place is approved.

`account.game_login.confirm_new_address` says whose logins are held:

| Value | Whose game logins are held | How a place is approved |
| --- | --- | --- |
| `off` | Nobody's. The password alone. | — |
| `two_factor` (default) | Accounts with two-factor login. | Completing a website login from that place (code included), turning two-factor login on from it, or the button on the dashboard, from anywhere. Where the codes come by mail, the link in the mail about the refused login does it too. |
| `all` | Every account. | As above for accounts with two-factor login. For the others: a link mailed to the account's address, or verifying that address (so a new account's first login works). Needs `smtp.host`. |

The rule underneath is that **a place is approved only by something besides the password**. For an account with an authenticator app that is the app, and never the mailbox; for any other account it is the mailbox, and never anything a password alone can do. Somebody who has learned a password therefore cannot approve their own address.

An approved network lapses after `trust_ttl` (90 days) without a game login from it; a refused login can be approved for `approval_ttl` (1h). The dashboard's *Game logins* section lists the approved places and the waiting requests, and lets the owner refuse a request or forget a place.

> [!WARNING]
>
> **The world has to see the player's real address**
>
> The place is the address the world server sees the connection come from. Behind a TCP load balancer that hides it, every player is one network and this protection does nothing. The same goes for the guessing limit's "known network" rule.

### Staff characters need two-factor login

A character with a staff level (`account.staff_mod_level` above 0 in the central database) can log in to the game only while its account has two-factor login on, **with an authenticator app**: codes by mail are not enough here. The game client shows "Login server rejected session. Please try again."; the portal's dashboard says why and links to the setting. Turning two-factor login off logs the account's staff characters out of the game.

This is about that one character: the account's other characters log in as before. `account.two_factor.staff_required: false` switches the rule off.

### Changing the password or disabling the account logs characters out

A character in the game is a connection a world holds, which neither a disabled account nor another password ends. So the portal asks the friends service to log every character of the account out — when an admin disables it, when the owner changes the password, and when a password is reset by mailed link. Name the friends services whose worlds can hold those characters:

```yaml
account:
  friends_server_addresses: ["127.0.0.1:2005"]
```

Empty (the default) asks nobody. The Helm chart sets it for you. The request carries [`internal_grpc.token`](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#3-multi-host-central-management-plus-world-hosts>) when one is set. [Deleting an account](<#deleting-an-account>) uses the same way: its characters are asked to leave the game first.

### Changing the email address

The address is the login name and where password-reset links go, so whoever controls it controls the account. Under *Settings*, a change asks for the current password (and the second factor where there is one), takes effect only when a link mailed to the **new** address is opened, and is told to the **old** address twice: when it is asked for, while there is still time to cancel it, and when it has happened. The link lasts an hour; setting a new password cancels a change that has not been confirmed.

A new password and a new address both end everything from before: every login on the website, what [other software](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>) was given on them, and every link and code that has been mailed.

### Seeing and ending website logins

*Settings* lists the browsers an account is logged in to the website with: the browser and system, the address it logged in from, when, and when it was last used. The owner can log out one of them, every one but the browser they are using, or all of those and the account's characters in the game with them (which needs `account.friends_server_addresses`). None of it asks for the password. The browser's name is what the browser says about itself, so it is a label and not evidence.

Somebody who knows the password can log in again, so changing it is what an owner should do who does not recognise a login; that ends all of them as well. None of this reaches [other software](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md#logging-out-banning-and-deleting>) the account is logged in to.

## Sharing the login with the game website

The game website does not log anybody in. The portal keeps the login pages and the session, and the website asks the portal whose session the browser has. goscape has [a website of its own](<https://goscape.github.io/goscape/rev-245.2/admin/website/index.md>) and a [developer portal](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md>) that do this; what follows is for any other.

```yaml
account:
  public_url: https://account.example.com
  session:
    cookie_domain: example.com               # only for server-side reading
  website:
    origins: ["https://www.example.com"]
```

- **To send somebody to log in**, link to `https://account.example.com/login?returnTo=https://www.example.com/somewhere`. After a completed login — the second factor included — the portal sends the browser back. `returnTo` is honoured only for an address on one of `website.origins` (or a path on the portal itself); anything else lands on the portal's dashboard. A browser that is already logged in is sent straight back.
- **To learn who is looking at a page**, call `GET /api/v1/session`:

  ```js
  const r = await fetch("https://account.example.com/api/v1/session",
                        {credentials: "include"});
  const s = await r.json();
  ```

  ```json
  {
    "authenticated": true,
    "account": {"id": 42, "email": "someone@example.com", "emailVerified": true,
                "displayName": "Some Name", "twoFactor": false,
                "twoFactorMethod": "None", "admin": false,
                "createdAt": "2026-12-23T10:00:00Z"},
    "characters": [{"id": "6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41", "name": "some_name",
                    "createdAt": "2026-12-23T10:05:00Z"}],
    "csrfToken": "…",
    "urls": {"login": "…", "logout": "…", "register": "…",
             "dashboard": "…", "settings": "…"}
  }
  ```

  It answers `200` whether or not anybody is logged in; `authenticated` says which. `account.id` is the stable identifier of the person — an email address can change, the id does not, so key stored data on it. `displayName` is the name to show: that of the character the owner picked, or empty until they have picked one. It can change too. `twoFactorMethod` is `None`, `App` or `Mail`: ask for `App` where a second factor matters. `admin` means the portal's admin group and says nothing about staff rights in the game, which belong to a character. A character's `id` is the one the [hiscores API](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md#how-players-are-named>) gives it: it is the character's for good, while the name may change.

  A portal that cannot read the session answers `500` with an error of the [same shape](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md#errors>) as the hiscores API's. Treat the person as not logged in for the moment. - **To log out**, post a form to `urls.logout` with the field `csrf` (the reply's `csrfToken`) and, optionally, `returnTo`.

The website's own server can ask the same question by passing on the `Cookie` header of the request it is answering. For it to be sent the cookie at all, the portal has to set it for the parent domain — that is `session.cookie_domain`. Every host under that domain is then sent the session cookie, so name a domain you control all of.

The full contract is OpenAPI 3.0, served by the portal itself at `/api/v1/openapi.yaml`.

> [!WARNING]
>
> **Same site only**
>
> The website has to be on the same registrable domain as the portal (`www.example.com` and `account.example.com`): browsers do not send the session cookie along with a request from another site. Software on **another** site, and software you did not write yourself, uses [OpenID Connect](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>) instead. Both name a person by the same number: `account.id` here is the subject (`sub`) there.

All three settings are off by default: with `website.origins` empty, only the portal's own pages can read the session and `returnTo` can only point at the portal.

## What is kept, and for how long

The portal deletes what has run out when it starts and once an hour: website logins past `account.session.idle_ttl` or `absolute_ttl`, mailed links (used or not) past their time, address changes nobody confirmed, game logins nobody approved, approved places past `trust_ttl`, apps that made no use of a [player's yes](<https://goscape.github.io/goscape/rev-245.2/admin/player-data/index.md>) for 90 days, and finished runs of wrong passwords. All of these had stopped counting already; deleting them only keeps addresses and names from piling up in the database. There is nothing to configure, and several account services on one database may all do it.

Two records have no end of their own, so they are given one:

| Setting | Default | What is deleted |
| --- | --- | --- |
| `account.retention.audit_log` | `8760h` (a year) | Rows of the audit log that are older. A ban or mute stays in force without its row. |
| `account.retention.known_networks` | `4320h` (180 days) | Networks an account has not logged in from for that long. |

`0` keeps them for good. Any other value must be at least 24 hours.

The login service has one of its own, for what it keeps of each login to the game: when it was, from which address, and the id that the [events](<#what-it-records>) of that stay go by. That is `login.session_retention`, `4320h` (180 days) by default.

Accounts are kept until their owner deletes them.

## Renaming a character

An administrator can give a character another name, on the account's admin page. Its owner is told by mail, and logs in to the game with the new name from then on. The character keeps everything: progress, hiscores, its place on friends' and ignore lists, the apps that may see it, and its id in the APIs.

Owners cannot do it themselves unless you turn that on: in the game of these revisions players could not change their names. With `account.rename.by_owner: true` they can, under *Settings*, with the current password (and the second factor where there is one).

| Setting | Default |  |
| --- | --- | --- |
| `account.rename.by_owner` | `false` | Whether owners can rename their characters. Administrators always can. |
| `account.rename.every` | `672h` (28 days) | How long after a character was renamed its owner can rename it again: at least 24 hours. |
| `account.rename.hold` | `2160h` (90 days) | How long nobody else can have the old name: at least 24 hours. The character itself can have it back. |

- **Nobody renames a character that is in the game.** The game knows its players by name.
- **An owner who can rename** still cannot do it to a staff character, or to one that is banned or muted at the moment. A ban or a mute is the character's and not the name's: it stays.
- **An administrator does not have to wait**, and can rename those too. "Nobody can have the old name again" is for a name that should not have been there. The admin page also lists what each character was called before.
- **Save files are not renamed.** They keep the name the character was created with. If somebody else is given that name later, their file is called by their public id. Wherever a file is not called by its character's name, the column `save_name` of the `account` table says what it is called.
- [Software that shares the login](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>) is told the new name when the person next logs in there, and the [event feed](<https://goscape.github.io/goscape/rev-245.2/admin/event-feed/index.md>) has an event of its own for it.

## Deleting an account

An owner can ask for their account to be deleted, under *Settings*, with the current password (and the second factor where there is one). Then `account.deletion.wait` begins, 30 days by default. During it the account works as before, its pages say when the end is, and the owner can take the request back with one button. Setting a new password by mailed link takes it back too: that is what the mail tells an owner to do who did not ask. The owner is mailed at once, three days before the end, and when it has happened. An admin can start and stop the same thing on the account's admin page, for an owner who cannot log in.

| Deleted | Kept |
| --- | --- |
| The email address, the password, the two-factor secret, linked identities, website logins, known and approved networks | The characters' **names**, so that nobody else is given them |
| The characters' save files, in every profile, and their hiscores, friend and ignore lists and login history | **Bans and mutes** on the characters |
| The details of the audit log's rows about the account | Those rows themselves, without details, until `retention.audit_log` |
| Their personal team in the [developer portal](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md#when-an-account-is-deleted>), with its apps | Apps of teams that have others in them, without the owner's name |
| The [history of their experience](<https://goscape.github.io/goscape/rev-245.2/admin/player-data/index.md>), and every yes they gave to an app |  |
| What the [event feed](<https://goscape.github.io/goscape/rev-245.2/admin/event-feed/index.md>) said about their characters. In the days after, it tells the software that reads it, for each character by itself, that the player with this id is gone | Each character's public id, the one the APIs named it by. It says nothing about the owner, and nobody else is given it. |
|  | A **hash** of a linked Discord account, so that it cannot vouch for another account here. An admin can release it. |

A character that is in the game when the time comes is logged out first, which needs `account.friends_server_addresses`; without it the deletion waits up to a day for the player to leave. Save files are deleted by each `login` service, within an hour, on the disk it keeps them on.

`account.deletion.wait: 0` offers no deletion; any other value must be at least 24 hours.

> [!WARNING]
>
> **What a deletion does not reach**
>
> **Backups** still hold the account until they are thrown away, and restoring one brings the account back. **Events already sent to Kafka** stay too, and they carry character names, account ids and addresses. For those the `login` service announces every deleted character as an event of its own (`account_deleted`), once a day for 30 days, so that whatever keeps the records can erase what it has about the character; the events themselves go when the topic's retention ends. If you promise people a deletion, see to it that both happen. **Other software** the account was used on keeps what it has, and so do apps that the player let see a character.

## Behind a reverse proxy

Every limit on this page that speaks of an address or a network needs the real one. Behind a reverse proxy or a gateway, list the proxy in `account.trusted_proxies`; otherwise every visitor shares the proxy's address, the per-address limits become one bucket for the whole site, and every visitor looks like one network to the guessing limit.

## Software for your staff

The portal's admin pages are for looking after accounts, one at a time. For a team of staff there is [goscape-admin](<https://goscape.github.io/goscape/rev-245.2/admin/admin-portal/index.md>), a portal of its own. It works by a service that software of yours can use as well: a page with a player's history, a bot that bans from a chat room, a list of worlds. Such software asks **StaffService**, a gRPC service on the same port as AccountService (`2006`):

| What it can do | Calls |
| --- | --- |
| Find characters and accounts, and see who is in the game, banned or muted | `SearchCharacters`, `GetCharacter`, `ListOnline`, `ListRestricted`, `SearchAccounts`, `GetAccount` |
| Act on a character | `RestrictCharacter` (ban, mute, change or end it), `KickCharacter`, `RenameCharacter` |
| Act on an account | `SetAccountStatus`, `ResetTwoFactor`, `SendPasswordReset`, `SendVerification`, `RequestAccountDeletion`, `CancelAccountDeletion` |
| Speak to the worlds | `ListWorlds`, `Broadcast`, `ScheduleShutdown` |

The contract, with a comment on every call, is `proto/staff/staff.proto` on each revision branch. Switch it on with a key of its own:

```yaml
account:
  staff_token: "${ACCOUNT_STAFF_TOKEN}"          # 32 characters or more: openssl rand -hex 32
  friends_server_addresses: ["127.0.0.1:2005"]   # for kicks, messages and stopping worlds
internal_grpc:
  token: "${GOSCAPE_INTERNAL_GRPC_TOKEN}"        # the login service uses the same port
```

Each request carries `authorization: Bearer <staff_token>`. Without a key set, every call is refused.

- **The key can do less than `account.admin_token`**, so that staff software need not hold that one. No answer has a password, a link or another secret in it. No call changes who is an administrator, and accounts of administrators and characters with a staff level are out of its reach.
- **Your software says who did it.** Every call that changes something has a `by`: the staff member and their reason. Both go into the audit log, and the reason nowhere else. goscape cannot tell whether it is true, so give the key to nothing that does not make sure of who its users are; [logging in with a portal account](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>) is made for that.
- **A character is a number here**, its `account.id`, which the event records have as well. It stays the same when the character is renamed. Do not show it to players: what they and the public APIs go by is another one.
- **Keep the port private.** It has no encryption of its own. With the Helm chart it is `goscape.account.staffService`, which also opens the port in the NetworkPolicy for the pods you name.

## What it records

- **The audit log** (the portal's admin pages) has a row for each of the above: `login.throttled`, `login.2fa_failed`, `game_login.unconfirmed`, `game_login.approve` / `refuse` / `forget`, `account.email_change_request` / `email_change` / `email_change_cancel`, `account.password_change`, `account.password_reset`, `account.game_logout`, `account.session_end` / `session_end_others` / `session_end_all`, `account.display_name`, `account.mail_step_enable`, `account.delete_request` / `delete_cancel` / `delete`, `character.rename`, `oidc.connect` / `disconnect`, `app.connect` / `disconnect`.
- **Events.** With [event export](<https://goscape.github.io/goscape/rev-245.2/admin/operations/index.md#event-export>) on, every auth event (login, refused login, ban or mute) carries `portal_account_id` beside the character's `account_id` — the person, where the character is one of theirs — so a consumer can group a person's characters. It is `0` under `auth_mode: local`. A login also says how many days old the portal account is, whether its address is at a provider of throwaway mailboxes, and how many days old the linked Discord account is. The address itself and the Discord account's id are not sent. A refused login's reason says when it was the guessing limit (`REASON_RATE_LIMITED`), an unapproved place (`REASON_ADDRESS_UNCONFIRMED`) or a staff character without two-factor login (`REASON_STAFF_NEEDS_TWO_FACTOR`).

## Settings at a glance

| Key | Default | What it does |
| --- | --- | --- |
| `account.gate.providers` | `[email, discord]` | What lets an account create characters; any one is enough. |
| `account.disposable_email.extra` / `allow` | `[]` | Corrections to the list of throwaway-mail providers. |
| `account.login_throttle.threshold` | `5` | Wrong passwords in a row before waits begin; `0` turns the limit off. |
| `account.login_throttle.base_delay` / `max_delay` | `30s` / `15m` | The first wait, and the longest. |
| `account.login_throttle.reset_after` | `24h` | A run of wrong passwords is forgotten after this long without an attempt. |
| `account.network.ipv4_prefix` / `ipv6_prefix` | `24` / `64` | What counts as one network. |
| `account.argon2.max_concurrent` | `4` | Passwords hashed at the same time, each of which takes 64 MiB. Whoever logs in while there are that many waits for up to 2 seconds, and is asked to try again after that. |
| `account.game_login.confirm_new_address` | `two_factor` | Whose game logins need an approved place: `off`, `two_factor`, `all`. |
| `account.game_login.trust_ttl` | `2160h` | An approved place lapses after this long unused; `0` never. |
| `account.game_login.approval_ttl` | `1h` | How long a refused login can be approved for. |
| `account.two_factor.staff_required` | `true` | A character with a staff level can log in to the game only while its account has two-factor login on, with an app. |
| `account.retention.audit_log` | `8760h` | How long rows of the audit log are kept; `0` for good. |
| `account.retention.known_networks` | `4320h` | How long a network nobody logs in from any more is remembered; `0` for good. |
| `login.session_retention` | `4320h` | How long the record of a login to the game is kept; `0` for good. |
| `account.rename.by_owner` | `false` | Whether owners can rename their characters; administrators always can. |
| `account.rename.every` | `672h` | How long after a character was renamed its owner can rename it again, where owners can. |
| `account.rename.hold` | `2160h` | How long nobody else can have a name that a character gave up. |
| `account.deletion.wait` | `720h` | How long after an owner's request the account is deleted; `0` offers no deletion. |
| `account.friends_server_addresses` | `[]` | Friends services asked to log an account's characters out. |
| `account.staff_token` | `""` | The key for [software for your staff](<#software-for-your-staff>); empty switches the service off. |
| `account.session.cookie_domain` | `""` | Parent domain for the session cookie. |
| `account.website.origins` | `[]` | Origins that may read the session and be a `returnTo` target. |
| `account.oidc.signing_keys` / `clients` | `[]` | [Other software](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>) that logs people in with their account. |

Every `account.*` key at its default, with its command-line flag, is in the [Config reference](<https://goscape.github.io/goscape/rev-245.2/admin/config-reference/index.md>).
