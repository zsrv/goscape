# goscape with Docker Compose

Everything goscape has, on your own machine, to try it out: the game and a client for it
in the browser, the account portal, the website, the developer portal, the APIs, a
database, and a mailbox that every mail ends up in. It needs Docker 25 or newer with its
Compose, and nothing else.

```bash
git clone https://github.com/goscape/goscape.git
cd goscape/compose
docker compose up -d
```

| Address | What is there |
|---|---|
| <http://localhost:8084> | The website |
| <http://localhost:8081> | The account portal |
| <http://localhost:8088> | The game, in the browser |
| <http://localhost:8025> | The mailbox |
| <http://localhost:8085> | The developer portal |
| <http://localhost:8082/v1/openapi.yaml> | The hiscores API |
| <http://localhost:8086/v1/openapi.yaml> | The event feed |
| <http://localhost:8087/v1/openapi.yaml> | The player data API |

## Playing

1. [Register](http://localhost:8081/register). The address can be made up, such as
   `me@example.com`.
2. Open the mail in the [mailbox](http://localhost:8025) and confirm the address.
3. Create a character in the portal.
4. [Play](http://localhost:8088): the character's name, and the password of the account.

To skip all that and log in with any name and password, switch `OPEN_LOGIN` on
([Settings](#settings)).

The [desktop client](https://github.com/goscape/goscape-client) of the same revision plays
here too. It looks for a server on this machine if it is not told otherwise.

## Settings

Copy `.env.example` to `.env`, change it, and run `docker compose up -d` again. It has the
game revision, `OPEN_LOGIN`, `DEVELOPER_COMMANDS` (everybody in the game may use them), and
images of your own instead of the published ones. Every revision has players and accounts
of its own, which are still there when you come back to it.

The server's own configuration is `goscape.yaml`. After a change to it:
`docker compose restart goscape`.

## The administrator

Whoever has registered can be made an administrator, who has pages of their own in the
account portal and the developer portal:

```bash
docker compose exec goscape goscape-cli account bootstrap-admin me@example.com
```

The developer portal asks everybody for two-factor login with an authenticator app, on the
account portal under Settings. Any such app will do.

## Trying your own code

In a checkout of the revision's branch:

```bash
make content                                          # once: the game's files
make goscape-image OCI=docker IMAGE_TAG=dev
```

Then put `GOSCAPE_IMAGE=goscape/goscape:dev` into `.env`. For the client it is
`make web-image OCI=docker WEB_IMAGE=goscape/goscape-client-web:dev` in goscape-client, and
`CLIENT_IMAGE`.

## Afterwards

```bash
docker compose pull && docker compose up -d   # the newest release of the revision
docker compose down                           # stop; players and accounts are kept
docker compose down --volumes                 # and delete them, for the revision in .env
```

What is running starts again with Docker, after a restart of the computer too, until you
take it `down`.

**PostgreSQL opens only a volume that the same major version has made.** If `compose.yaml`
has gone from one to the next, 19 to 20 for example, the database does not start, and its
log says why. Either begin anew, with `docker compose down --volumes`, or take the accounts
along, which begins before the change:

```bash
docker compose exec database pg_dump -U goscape -Fc goscape > goscape.dump   # with the old one
docker compose down
docker volume rm goscape-database-rev291
docker compose up -d database                                                # with the new one
docker compose exec -T database pg_restore -U goscape -d goscape < goscape.dump
docker compose up -d
```

## Not for the public

Every port is open to your own machine only, and has to stay that way: the passwords are
in `compose.yaml`, nothing is encrypted on the way, and the sites call themselves
`localhost`. For a server that other people play on, there are the
[deployment guide](https://goscape.github.io/goscape/latest/admin/deployment/) and the
[Helm chart](https://github.com/goscape/helm-charts).
