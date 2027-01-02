# The admin portal

[goscape-admin](<https://github.com/goscape/goscape-admin>) is a website for the people who run a server. It is a program of its own, with its own releases, and a **goscape extension** with no equivalent in upstream Engine-TS. One goscape-admin serves every revision of the game.

|  | It needs | You get |
| --- | --- | --- |
| **The portal** | PostgreSQL, and a goscape to ask | Look players up, mute, ban, log out and rename them; help with a website account or disable it; send the worlds a message or shut them down with a countdown; staff accounts with groups and roles; cases; a record of who did what |
| **The portal and the analysis** | also Redpanda (or Kafka) and ClickHouse, and a goscape that [sends its events](<https://goscape.github.io/goscape/rev-245.2/admin/operations/index.md#event-export>) | All of that, and alerts about botting and real-world trading, a page for every account, groups of linked accounts, recorded sessions to watch, reports |

Start with the portal. The analysis can be added later, and nothing is lost by it.

The [account portal's](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md>) own admin pages stay as they are and need nothing of this. They are enough for one or two administrators. goscape-admin is for a team: each member has their own sign-in and only the permissions you give them, what they did is on a record that shows when somebody has tampered with it, and they can act on characters that are in the game.

## How the two talk

goscape-admin asks goscape for everything about players, accounts and worlds, each time, by the [service for staff software](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#software-for-your-staff>). It never opens goscape's database, and goscape knows nothing of it. So either can be stopped or updated without the other.

The service came with goscape `v0.2.0`. To an older server the portal says that it is too old.

## Connecting it to your server

**1\. Make the secrets**: one key for the service, and a secret and a signing key for [signing in](<https://goscape.github.io/goscape/rev-245.2/admin/single-sign-on/index.md>) with a goscape account:

```bash
openssl rand -hex 32      # the key: STAFF_TOKEN
openssl rand -hex 32      # the secret: ADMIN_OIDC_SECRET
openssl genrsa -out /etc/goscape/oidc.pem 2048
chmod 600 /etc/goscape/oidc.pem      # readable by the user goscape runs as
```

**2\. Add this to goscape's configuration**, and restart it:

goscape.yaml

```yaml
account:
  enable: true
  public_url: https://account.example.com
  staff_token: "${STAFF_TOKEN}"                  # with --config.expand-env
  friends_server_addresses: ["127.0.0.1:2005"]   # for kicks and messages
  oidc:
    signing_keys: [/etc/goscape/oidc.pem]
    clients:
      - id: goscape-admin
        name: Staff portal                       # what people are asked about
        secret: "${ADMIN_OIDC_SECRET}"
        redirect_uris: ["https://staff.example.com/login/goscape/callback"]
```

**3\. Get goscape-admin**, from its [releases](<https://github.com/goscape/goscape-admin/releases>) or as the image `ghcr.io/goscape/goscape-admin`. Its [README](<https://github.com/goscape/goscape-admin#from-a-release>) starts it on your own computer in two commands, and that is the way to have a look at it first.

**4\. Tell it about your server.** For a real one, start from the preset `deploy/bundled/goscape.prod.yaml` in the release. These are the settings that have to fit what you gave goscape:

goscape-admin.yaml

```yaml
staffportal:
  game:
    address: 127.0.0.1:2006                      # goscape's account.grpc_listen_port
    staff_token: "${STAFF_TOKEN}"                # the same key
  auth:
    goscape:
      issuer: https://account.example.com        # goscape's account.public_url
      client_id: goscape-admin
      client_secret: "${ADMIN_OIDC_SECRET}"      # the same secret
      redirect_url: https://staff.example.com/login/goscape/callback
```

The addresses have to be the same on both sides **to the letter**: a slash too many is another address. goscape-admin itself has to reach the issuer's address, not only the browsers of your staff.

> [!CAUTION]
>
> **Keep port 2006 private**
>
> It is not encrypted, and whoever reaches it with the key can do what an administrator of the portal can. Have both programs on one host, or in a private network.

**5\. Let the first person in.** Sign in with the emergency administrator, the one password that goscape-admin has of its own (`staffportal.auth.bootstrap_username`). Open your goscape account under **Website accounts** and press **Give access**. It needs an authenticator app, which is under *Settings* on the account portal.

From then on your staff press **Sign in with goscape**, and the emergency password is for the day when goscape is down.

## What decides who may do what

goscape says **who** somebody is, and goscape-admin **what they may do** there: an administrator adds each person and gives them a group. A staff level in the game gives nobody anything in the portal, and a role in the portal gives nobody a staff level.

goscape keeps the last word. Characters with a staff level and the accounts of administrators are out of the portal's reach, whoever asks. Those are looked after on the account portal's own admin pages.

What was done is recorded twice. The [audit log of goscape](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#what-it-records>) has who, what and why. goscape-admin's own record cannot be changed afterwards, so it names players by number only and leaves the reason out: that way a player who has their account deleted is forgotten here too.

## Adding the analysis

The game server has to write down what happens in it. That is [event export](<https://goscape.github.io/goscape/rev-245.2/admin/operations/index.md#event-export>), with `packetcapture` as well if sessions are to be watched. Point it at the same Redpanda that goscape-admin reads.

> [!CAUTION]
>
> **This is personal data**
>
> It has what players write to each other, when and where they play, and, with `packetcapture`, everything they see. Tell your players, and let few people at it.

goscape-admin creates its tables in ClickHouse by itself, each with a limit on how long it keeps what is in it. The release has a Docker Compose stack with all of it to try, and [its guide](<https://github.com/goscape/goscape-admin/blob/main/deploy/bundled/README.md>) leads through it with made-up data. What each model looks for is in [its overview](<https://github.com/goscape/goscape-admin/blob/main/docs/detection-models-overview.md>). They report, and never act: what follows from an alert is for a person to decide.

## On Kubernetes

goscape's Helm chart has both halves of step 2: `goscape.account.staffService` and `goscape.account.oidc`. Its [README](<https://github.com/goscape/helm-charts/blob/main/charts/goscape/README.md#the-admin-portal>) has them together, with the Secrets to make. There is no chart for goscape-admin itself so far; its image takes its configuration from a file that you mount.

## When it does not work

| goscape-admin says | Look at |
| --- | --- |
| The game server does not answer, or cannot reach its worlds | Is goscape up, is the address right, and does a firewall drop it? |
| It does not accept this portal's key | `staff_token` is not the same on both sides, or goscape's is empty |
| It is older than this portal | goscape is older than `v0.2.0` |
| Its world could not be told | `friends_server_addresses` is missing at goscape. A ban holds all the same, from the next login on |
| goscape shows a page about an address it does not know | `redirect_url` is not in `redirect_uris` to the letter |

Everything else about running it is in [its runbook](<https://github.com/goscape/goscape-admin/blob/main/docs/operations/runbook.md>): production settings, backups, rotating the secrets, updates.
