# Player's Guide

This guide is for people who want to *play* on a goscape server: what you need to connect, how logging in works, and where to look up the items, NPCs, places, and commands that exist in the game world.

goscape is a **server** — it does not include a game client. You play through the LostCityRS Java game client, which talks to a goscape server over the network. A **revision** is a numbered snapshot of the RuneScape game (its map, items, NPCs, and rules) that the server and client must agree on. These pages describe game revision **245.2**. If you are looking at a different server, use the **version selector in the header** to switch this documentation to the matching revision.

## What you need

To play you need the **LostCityRS Client-Java** build that matches the server's revision. Client and server speak a wire protocol that changes between revisions, so a rev-245.2 client will not work against a server built for another revision, and vice versa.

Each revision branch pins the exact upstream client commit it was built and tested against. Rather than repeat commit hashes here (they change as the port advances), the pins are recorded in one place and treated like a lockfile — see the [References & pins](<https://goscape.github.io/goscape/rev-245.2/contributor/references-pins/index.md>) page in the Contributor's Guide, which lists the pinned `Client-Java` commit for every revision alongside the other upstream sources.

## Connecting to a server

You connect to a goscape server that someone else (the **server operator**) is running. From them you need one thing: the **host address** of the machine the server runs on. Point your client at that host and it reaches the server through two network listeners:

- **World (TCP)** — the port your client talks to for live gameplay: movement, chat, combat, everything you do in the world. By default this is TCP port `43594`, the classic RuneScape game port.
- **OnDemand (HTTP)** — an HTTP service the client downloads the game cache from (the map, models, and other assets it needs to render the world). By default this is port `8080`.

Both ports are configurable by the operator, so the numbers above are only the defaults. Everything about wiring a client to a running server — the full list of listeners, and how a client that runs on a different machine reaches them — is covered from the operator's side in the Administrator's Guide under [Connecting a client](<https://goscape.github.io/goscape/rev-245.2/admin/quickstart/index.md#connecting-a-client>).

## Accounts and logging in

There is **no separate sign-up step**. You log in from the client with a username and a password, and whether that creates an account depends on one server setting:

- **When auto-registration is enabled** (`login.auto-register`, which is on by default), the *first* time you log in with a username, the server creates the account for that username and remembers the password you used. Every later login checks your password against that stored account.
- **When auto-registration is disabled**, logging in with a username the server has never seen is rejected as invalid credentials — the operator has to provide accounts some other way.

Passwords are **case-insensitive**: the server lowercases the password before storing and before checking it, so `Hunter2` and `hunter2` are the same password. Whether auto-registration is on is the operator's choice; it is one of the login settings documented in the Administrator's Guide [Config reference](<https://goscape.github.io/goscape/rev-245.2/admin/config-reference/index.md>).

### On a server with accounts

An operator can instead run the **account portal**, a website where you register with an email address and create your characters. On such a server:

- You log in to the game with a **character's name** and **your account's password** — the same password as the website's, and this one is case-sensitive. Nothing is created by a first login; make the character on the website first, and verify your email address. An address at a provider of throwaway mailboxes is not enough for that.
- After several wrong passwords in a row the server makes you wait, and the client says "Login attempts exceeded." By default the wait starts at half a minute and grows; the right password, once the wait is over, ends it.
- "Login server rejected session. Please try again." can mean the server is waiting for you to **approve the place you are logging in from**. Log in to the website from there — or, if you were mailed a link, open it — and try again. By default this applies to accounts with two-factor login.
- *Settings* is where you turn **two-factor login** on, with an authenticator app or with codes sent by mail.
- You are mailed when your account is used from a new place. If it was not you, set a new password.
- Outside the game you go by the **name of one of your characters**, and *Settings* is where you pick which. The operator may let you log in to a forum or a wiki with the same account; it shows that name there, and is never given your password.
- The operator may let other people's software, such as a clan's chat bot, know at once when a character reaches a new level. If so, *Settings* is where you can keep each of your characters **out of the event feed**.
- Somebody else's app may ask to see **one of your characters**: how much experience it gained, hour by hour, which also shows when you were playing. You are asked on the website and pick the character. The app is not told which other characters are yours, and *Settings* is where you disconnect it.
- If you **write software** for the game's APIs, the operator may run a developer portal on which you register it, with the same account.
- Pick a password nobody would guess: common words, runs like `qwerty123`, and your own address or character names are refused. Two or three short unrelated words are easy to remember and make a good one.
- Changing your password, or resetting it, normally logs your characters out of the game.
- *Settings* on the website shows where you are logged in to it, and can log those browsers out — one you left logged in somewhere, for example — and your characters in the game with them.
- *Settings* is also where you can **delete your account**. By default you have 30 days to change your mind: log in and take it back. After that your characters, their progress and their hiscores are gone for good, and nobody gets their names, you included.
- A character with a staff level can log in only while its account has two-factor login on with an authenticator app. Your other characters are not affected.

The operator's side of this is [Accounts and the portal](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md>).

## Reference tour

The rest of the Player's Guide is generated directly from the server's game data for this revision, so the numbers and names match exactly what is live on a rev-245.2 server. Use these as a lookup when you want to know what something is or where to find it. For a side-by-side of how the totals differ between revisions, see [Revision comparison](<https://goscape.github.io/goscape/rev-245.2/player/revision-comparison/index.md>).

- **[Commands](<https://goscape.github.io/goscape/rev-245.2/player/commands/index.md>)** — the text commands you can type in chat. These come in two families: `::` **engine cheat commands** (built into the server engine) and `~` **debugproc commands** (defined in the game's RuneScript content; the `~` prefix is itself configurable by the operator). All of them are gated behind **staff levels** and exist for administration and testing — an ordinary player account cannot run any of them. The page lists, for each engine command, the staff level it needs and whether it works on a production world, a development world or both.
- **[Items](<https://goscape.github.io/goscape/rev-245.2/player/items/index.md>)** — every object in the game, from coins to equipment, with each one's description, shop value, and properties, spread across several pages.
- **[NPCs](<https://goscape.github.io/goscape/rev-245.2/player/npcs/index.md>)** — the non-player characters that populate the world, such as townspeople, shopkeepers, and monsters.
- **[Locations](<https://goscape.github.io/goscape/rev-245.2/player/locs/index.md>)** — the world objects you see and interact with, such as doors, ladders, trees, and furniture (often called "locs").
- **[Music tracks](<https://goscape.github.io/goscape/rev-245.2/player/music/index.md>)** — the in-game music tracks and short jingles.
- **[Places](<https://goscape.github.io/goscape/rev-245.2/player/places/index.md>)** — the named world-map labels (regions and landmarks) and their map coordinates.
