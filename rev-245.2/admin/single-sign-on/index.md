# Logging in to other software

A forum, a wiki or a chat server can log people in with their account on [the portal](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md>), so that nobody needs a second password for it. The portal is an **OpenID Connect provider** for this, which most such software knows how to use. It is a **goscape extension**, part of the `account` module, and off until you register the first piece of software.

Your own game website does not need it: a website under the same domain [shares the login directly](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#sharing-the-login-with-the-game-website>).

## What a person sees

1. On the forum, they press "Log in".
2. The portal asks for their password, and the second factor where they have one. Somebody who is logged in to the portal already skips this.
3. The first time, the portal says what the forum will be told and asks which of their characters' **names** they want to go by. Somebody without a character is sent to create one first.
4. They are back on the forum, logged in.

The name is always that of one of the person's own characters, so nobody on the forum can call themselves what somebody else is called in the game. It is one name for all sites, and it can be changed under *Settings* on the portal; a site shows the new one the next time the person logs in to it, if it follows such changes at all.

*Settings* also lists the sites an account is used on, with a button to disconnect each.

## What the software is told

| Scope it asks for | What it is told |
| --- | --- |
| `openid` | `sub`: a number that stands for the account. It never changes and is never given to anybody else. |
| `profile` | `name` and `nickname`: the name as people read it (`Some Name`). `preferred_username`: the same name as the game stores it (`some_name`). |
| `email` | `email` and `email_verified`, for software you allowed it (`email: true`). Left out otherwise. |
| `groups` | `groups`: `staff` and `staff-<level>` when the character the person goes by has a staff level, and an empty list otherwise. |

It is never told the password or the names of the person's other characters.

**Staff rights belong to a character**, here as in the game. A person whose staff character is called `Mod Example` is in the `staff` group while they go by that name, and not while they go by the name of an ordinary character.

> [!WARNING]
>
> **Have software recognise people by `sub`**
>
> Most software does so by itself. Where there is a choice, never pick the email address or the name: both can change.

## Turning it on

**1\. Make a signing key.** The portal signs what it says with it:

```bash
openssl genrsa -out /etc/goscape/oidc.pem 2048
chmod 600 /etc/goscape/oidc.pem      # readable by the user goscape runs as
```

**2\. Register the software**, with a secret of its own (`openssl rand -hex 32`):

```yaml
account:
  public_url: https://account.example.com
  oidc:
    signing_keys: [/etc/goscape/oidc.pem]
    clients:
      - id: forum
        name: The Forum                    # what people are asked about
        secret: "${FORUM_OIDC_SECRET}"     # with --config.expand-env
        redirect_uris: ["https://forum.example.com/auth/oidc/callback"]
        post_logout_redirect_uris: ["https://forum.example.com/"]
        email: true
```

| Key | What it is |
| --- | --- |
| `id` | The name the software gives itself: letters, digits, `-`, `_` and `.`. |
| `name` | What people see. |
| `secret` | At least 32 characters. |
| `public` | `true` for software that runs in the browser or on people's own machines and so cannot keep a secret. It has none then, and has to use PKCE. |
| `redirect_uris` | Where people are sent back to. Compared to the letter, without wildcards, so copy it from the software's documentation. It has to be `https`, except on the machine itself (`localhost`). |
| `post_logout_redirect_uris` | Where the software may send people after logging them out. |
| `email` | Whether it may be told people's address. |

**3\. Restart the portal** and check that it answers:

```bash
curl https://account.example.com/.well-known/openid-configuration
```

**4\. Set the software up** with three things: the address of the portal (`public_url`; some software wants the address from step 3 instead), the `id` and the `secret`.

On Kubernetes the key and the secrets come from one Secret, named by `goscape.account.oidc.existingSecret`, and the software is listed in `goscape.account.oidc.clients`; the chart's README has an example.

## Setting up particular software

For goscape's own portal for staff, see [The admin portal](<https://goscape.github.io/goscape/rev-245.2/admin/admin-portal/index.md>).

These follow each product's own documentation as of December 2026. None of them has been tried against goscape, so test with an account that is not yours before you let players in.

### Discourse

The [OpenID Connect plugin](<https://meta.discourse.org/t/discourse-openid-connect-oidc/103632>). Its address to come back to is `https://forum.example.com/auth/oidc/callback`.

| Site setting | Value |
| --- | --- |
| `openid_connect_enabled` | on |
| `openid_connect_discovery_document` | `https://account.example.com/.well-known/openid-configuration` |
| `openid_connect_client_id` | `forum` |
| `openid_connect_client_secret` | the secret |
| `openid_connect_authorize_scope` | `openid profile email` |
| `openid_connect_use_pkce` | on |
| `openid_connect_groups_claim` | `groups`, if you want staff in a Discourse group; add `groups` to the scope as well |

Set `email: true` for it: a forum writes to its members.

### BookStack

[Its OpenID Connect guide](<https://www.bookstackapp.com/docs/admin/oidc-auth/>). Its address to come back to is `https://wiki.example.com/oidc/callback`. In its `.env`:

```ini
AUTH_METHOD=oidc
OIDC_NAME="Example account"
OIDC_DISPLAY_NAME_CLAIMS=name
OIDC_CLIENT_ID=wiki
OIDC_CLIENT_SECRET=the-secret
OIDC_ISSUER=https://account.example.com
OIDC_ISSUER_DISCOVER=true
OIDC_END_SESSION_ENDPOINT=true
```

It asks for the email address by itself, so set `email: true`. With `OIDC_END_SESSION_ENDPOINT=true`, logging out of the wiki logs people out of the portal too; list the addresses its guide names for that (`https://wiki.example.com` and two under `/login`) in `post_logout_redirect_uris`.

### MediaWiki

The extensions [PluggableAuth](<https://www.mediawiki.org/wiki/Extension:PluggableAuth>) and [OpenID Connect](<https://www.mediawiki.org/wiki/Extension:OpenID_Connect>). The address to come back to is the full address of `Special:PluggableAuthLogin`, for example `https://wiki.example.com/wiki/Special:PluggableAuthLogin`. In `LocalSettings.php`:

```php
wfLoadExtension( 'PluggableAuth' );
wfLoadExtension( 'OpenIDConnect' );

$wgPluggableAuth_Config[] = [
    'plugin' => 'OpenIDConnect',
    'data' => [
        'providerURL' => 'https://account.example.com',
        'clientID' => 'wiki',
        'clientsecret' => 'the-secret',
        'scope' => [ 'openid', 'profile', 'email' ],
        'codeChallengeMethod' => 'S256',
    ],
];
$wgGroupPermissions['*']['autocreateaccount'] = true;
```

`codeChallengeMethod` needs version 8.2.0 of the extension. The wiki takes the person's name from `preferred_username` when it first sees them, and keeps it: a name changed on the portal later is not changed on the wiki.

### Anything else

Look for "OpenID Connect", "OIDC" or "generic OAuth" in its documentation. It has to support the **authorization code flow** and `RS256`, which practically all of it does. If you have to enter the addresses one by one, they are in the reply of step 3 above.

## Logging out, banning and deleting

Each site keeps a login of its own, which begins when the person logs in there. The portal cannot end it. So these do **not** log anybody out of a site they are already logged in to:

- logging out of the portal, or *Log out everywhere else*,
- changing or resetting the password,
- disconnecting the site under *Settings*,
- an admin disabling the account.

What they do is stop the next login: a disabled account can log in nowhere, and a disconnected site asks again. To throw somebody out of the forum, use the forum's own tools as well.

The other direction works. Software that supports it can log a person out of the portal when they log out of the software.

- **Bans and mutes are not passed on.** They belong to a character and to the game; whether somebody banned in the game may write on the forum is the forum's decision.
- **[Deleting an account](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#deleting-an-account>)** does not reach the sites it was used on. The portal tells the owner to ask them.

## Replacing the signing key

Software remembers the key for a while, so change it in three steps:

1. Add the new key as the **second** one in `signing_keys` and restart. It is announced and not used yet.
2. A day later, put the new key first and restart. It signs from now on.
3. Another day later, take the old key out and restart.

If the old key has become known to somebody else, put the new key in its place at once and restart. Logins that are under way at that moment fail and have to be started again.

## What is not there

- **Refresh tokens and access for other purposes.** A login tells a site who somebody is, once. It gives the site no access to the account. Software that wants to see a player's own data asks for that by itself: [Player data](<https://goscape.github.io/goscape/rev-245.2/admin/player-data/index.md>).
- **Software registering itself.** Only what is in the configuration can log people in.
- **Telling the sites that somebody logged out** (back-channel logout); see above.
