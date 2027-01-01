# The game's website

`website` is a small website for the game: news, hiscores and how many players are online. It is a **goscape extension** with no equivalent in upstream Engine-TS. It has no accounts of its own and writes nothing: people log in at the [account portal](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md>), and the website asks the portal who is looking at it.

## Enabling it

The module ships disabled, and it needs to know its own address:

```yaml
website:
  enable: true
  public_url: https://www.example.com   # scheme and host only
  title: My Game
  play_url: https://play.example.com    # where "Play now" leads; empty: no link
  http_listen_address: 127.0.0.1
  http_listen_port: 8084
```

It reads the central database (the `database:` block shared with `login`), so with the SQLite backend it has to run where that file is. It is meant to face the internet, behind a reverse proxy that terminates TLS. List that proxy in `website.trusted_proxies`: the limit on how many pages one address may ask for (`request_limit`, 120 a minute) goes by the visitor's address (with IPv6, one `/64`), and without the setting every visitor has the proxy's.

## News

Point `website.news_dir` at a directory. Each item is one Markdown file, named after its date and the address it gets:

```text
news/
  2026-12-27-new-world.md      → https://www.example.com/news/2026-12-27-new-world
  2026-12-20-holiday-event.md
```

```markdown
# A new world

World 2 opened today. This paragraph also stands on the front page.

## What is different there

…
```

- The first line is the title. The first paragraph is the summary on the front page.
- An item dated in the future appears on its day (UTC).
- The directory is read again every 15 seconds. Nothing has to be restarted.
- A file that cannot be used (a name without a date, no title) is left out and named in the log; the rest of the news stays up.
- HTML in a file is left out and pictures are not shown.

## Hiscores and players online

The hiscores follow the same rules as the [Hiscores API](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md>): staff and banned characters do not appear. The website does not need that module to be running. It shows one profile, `website.profile` (default `main`).

The number of players online is the number of characters the central database has as logged in, for that profile and over all worlds. It is read again every ten seconds. After a world crashed it can be too high until that world is started again.

## Sharing the login with the portal

Give the two of them host names under one domain, such as `www.example.com` and `account.example.com`, and tell each about the other:

```yaml
account:
  enable: true
  public_url: https://account.example.com
  website:
    origins: ["https://www.example.com"]    # the website's public_url
  session:
    cookie_domain: example.com              # the domain both are under

website:
  enable: true
  public_url: https://www.example.com
  portal:
    url: https://account.example.com        # the portal's public_url
    internal_url: http://127.0.0.1:8081     # optional: how this process reaches it
```

"Log in" on the website then leads to the portal and comes back, and the website shows the visitor's characters. Without `portal.url` it is a website nobody logs in to.

All four settings are needed. A process that runs both modules says in the log at startup which one is missing.

> [!WARNING]
>
> **Every site under `cookie_domain` is sent the session**
>
> `account.session.cookie_domain` hands the portal's session cookie to every host under that domain, and whoever runs one of them can act as the people who visit it. Use a domain whose hosts are all yours.

When the portal does not answer, the website goes on working and shows everybody as logged out.

## Your own website instead

Nothing ties you to this one. The portal offers the same login to any website under the same domain; see [Sharing the login with the game website](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#sharing-the-login-with-the-game-website>). The hiscores are there for it as JSON through the [Hiscores API](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md>).

## On Kubernetes

`goscape.website.enabled=true` on a `SingleBinary` or `Management` release; see the website bullet in [Deployment scenarios](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#4-kubernetes-with-the-helm-chart>). News go in the chart's values or a ConfigMap of your own, and a new item is on the site about a minute after it was changed, without a restart.
