# Running on a public server

What Paylist does to keep a server on the internet safe, and what to set.

## Settings → Server

Admins keep the server's own settings in the app, under **Settings → Server**: its public URL, whether channels and AI models may use private addresses, and the human check on sign-in. Each can also be set with an environment variable (`PAYLIST_PUBLIC_URL`, `PAYLIST_ALLOW_PRIVATE_URLS=1` or `0`, `PAYLIST_TURNSTILE_SITE_KEY` with `PAYLIST_TURNSTILE_SECRET`), which wins: the page shows it, locked. A change applies at once, without a restart. How the server is deployed stays in environment variables: its address, data directory, secret, trusted proxies and cookies.

`paylist settings show` prints what's kept.

## Sign-in

- Accounts are made by an admin (or the first-run setup, while there are none); nobody can sign up.
- After 8 failed sign-ins in 15 minutes, from one address or for one email, sign-in waits. Changing your password is throttled the same way, so a stolen session can't be used to guess it.
- An attempt counts from when it starts, so many at once can't slip through together. Signing in to your own account clears the failures for that email, not those from your address.
- Behind a reverse proxy, the visitor's address is the one the proxy added last to `X-Forwarded-For`, or its `X-Real-IP`. The proxies believed are those in `PAYLIST_TRUSTED_PROXIES` (addresses or CIDR ranges, such as `127.0.0.1,172.18.0.0/16`), or without it any on loopback or a private address. Name yours when other machines on a private network can reach Paylist's port, such as a Docker port published to the world.
- The session cookie is `HttpOnly` and `SameSite=Lax`, and `Secure` over HTTPS: when the server serves TLS itself, when a trusted proxy says `X-Forwarded-Proto: https`, or always with `PAYLIST_SECURE_COOKIES=1`.
- Changing your password signs you out everywhere else, and gives this browser a new session. Your agent tokens keep working; revoke them in **Settings → Agent access**.
- An admin resetting a password (or `paylist user passwd`) signs the account out everywhere and revokes its agent tokens: a reset may follow the account being taken.

## What's kept secret

API keys and webhook headers are kept encrypted and never sent back to the browser. They go only to the address they were given for: changing a model's base URL (or provider) needs the key again, and changing a webhook's address needs its headers' values again, so nobody signed in as you, or holding one of your agent tokens, can send them elsewhere.

### Verify you are human

With [Cloudflare Turnstile](https://developers.cloudflare.com/turnstile/) keys, sign-in and first-run setup ask "Verify you are human" first:

1. In the Cloudflare dashboard, **Turnstile → Add widget**, with your server's hostname.
2. In **Settings → Server**, enter its site key and secret key, **Check the keys**, pass the check, and **Turn on**. The keys are saved only once they've passed, so wrong ones can't lock everyone out. The secret is kept encrypted, and never shown again.

Or start Paylist with `PAYLIST_TURNSTILE_SITE_KEY` and `PAYLIST_TURNSTILE_SECRET`.

The server checks each token with Cloudflare, and refuses sign-in when it can't reach it. Agent tokens (MCP) aren't asked. If sign-in gets stuck on the check later (keys revoked, the hostname changed), run `paylist settings turnstile off` where Paylist's data is; a running server stops asking within a minute.

## What the server connects to

A channel's webhook and an AI model's base URL are addresses people type in. Paylist only connects to public internet addresses for them, after DNS and through a proxy too (a name it can't look up itself is refused), and doesn't follow redirects: otherwise anyone with an account could make the server reach services only it can see (its own ports, the cloud's metadata address, the network behind it) and read what they answer. To use a local ntfy or Ollama, allow private addresses in **Settings → Server** (or set `PAYLIST_ALLOW_PRIVATE_URLS=1`).

## Shared with others

- A conversation shared with a ledger stops being shared when its owner leaves the ledger or is removed from it.
- A report's AI suggestion looks only into the ledger the report is about, not the account's other ledgers.

## In the browser

Every response says the app may not be put in another site's frame (`X-Frame-Options: DENY`, `frame-ancestors 'none'`), and changes need a JSON request from Paylist's own page. API responses are `Cache-Control: no-store`; keep your proxy or CDN from caching `/api/` and `/mcp` too.

## Checklist

- Serve it over HTTPS (Caddy, nginx), with a public URL (**Settings → Server**, or `PAYLIST_PUBLIC_URL=https://pay.example.com`), so links in reports and the MCP address don't come from a request's `Host`.
- Create the admin up front (`PAYLIST_ADMIN_EMAIL`, `PAYLIST_ADMIN_PASSWORD`, or `paylist user add -admin`): whoever opens a new server first becomes its admin.
- Keep `PAYLIST_DEV_FAKE` off.
- Don't let the proxy buffer responses: the agent's replies stream, and Paylist sends `X-Accel-Buffering: no` for nginx. Its idle timeout can stay as it is; streams send something every 15 seconds.
- Let only the proxy reach Paylist's port (`PAYLIST_ADDR=127.0.0.1:8080`, or with Docker `-p 127.0.0.1:8080:8080`), or set `PAYLIST_TRUSTED_PROXIES`.
- Review the agent tokens in use (**Settings → Agent access**).
- Back up `paylist.db` and `secret.key` together.
