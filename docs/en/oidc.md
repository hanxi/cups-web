# OIDC single sign-on

[简体中文](../oidc.md) · English

CUPS Web includes an OIDC client for standard providers (IdPs) such as Pocket ID, Keycloak, Authentik and Entra ID. OIDC is another way to establish a session: after verification it uses the same session and CSRF path as password login. API keys and guest mode are unaffected.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `OIDC_ENABLED` | `false` | Master switch. No OIDC routes are registered when off |
| `OIDC_ISSUER` | empty | IdP URL used for discovery. Required when enabled |
| `OIDC_CLIENT_ID` | empty | Required when enabled |
| `OIDC_CLIENT_SECRET` | empty | Required for confidential clients; PKCE is always used as well |
| `OIDC_REDIRECT_URL` | empty | Must match the callback registered at the IdP exactly, e.g. `https://cups.example.com/api/oidc/callback`. Required when enabled |
| `OIDC_SCOPES` | `profile email groups` | Extra scopes (`openid` is added automatically) |
| `OIDC_ADMIN_GROUP` | empty | Members become `admin`, everyone else `user`. Empty disables role mapping |
| `OIDC_ALLOWED_GROUP` | empty | When set, only members may sign in |
| `OIDC_AUTO_CREATE` | `true` | Create a local user on first sign-in. When `false`, unlinked accounts are rejected |
| `OIDC_USERNAME_CLAIM` | `preferred_username` | Claim used as the local username |
| `OIDC_LOCAL_LOGIN` | `true` | Local sign-in mode, see below |
| `OIDC_BUTTON_TEXT` | empty | Login button label; empty uses the default UI text |

### Local sign-in mode `OIDC_LOCAL_LOGIN`

| Value | Behavior |
| --- | --- |
| `true` | Password and passkey sign-in keep working (backward compatible) |
| `admin-only` | Only `admin` may use password / passkey. The login page shows just the OIDC button; open `#/login?local=1` for the local form (escape hatch when the IdP is down). Recommended |
| `false` | Local sign-in fully disabled. If the IdP is unavailable nobody can sign in. Use with care |

Rejected attempts on `/api/login` and passkey sign-in return `403 local login disabled`. API keys and guest mode are not affected by this switch.

With guest mode enabled, administrators can still open `#/login?local=1` to sign in locally. If OIDC sign-in fails, the login page stays open to show the error.

## Flow and security notes

- `GET /api/oidc/login` generates `state` / `nonce` / a PKCE verifier, stores them in a 5-minute HttpOnly cookie (`Path=/api/oidc`, `SameSite=Lax`) and redirects (302) to the IdP.
- Each sign-in attempt has its own cookie, so tabs can finish in any order. Starting a sign-in keeps up to three pending attempts from the browser alongside the new one. A tab whose cookie has been cleared can start again.
- `GET /api/oidc/callback` checks `state`, exchanges the code, verifies the ID token signature / `iss` / `aud` / `exp` / `nonce`, then creates the session. Failures redirect to `/#/login?oidc_error=<code>`.
- Identity is `(issuer, subject)`, stored in `oidc_identities`. 🚫 Existing local accounts are **never linked by username**, otherwise a same-named IdP user could take over a local administrator. Username collisions get a `-2`, `-3` suffix.
- The ID token must contain a nonempty `sub`. On first sign-in, if the username and email are unavailable or all 50 candidate names are unavailable, the server derives a fallback username from `(issuer, sub)`. Returning users keep their existing names.
- OIDC users get a random local password, so they cannot sign in with a password. With `OIDC_ADMIN_GROUP` set, the role is synced on every sign-in; protected accounts (`admin`, `guest`) are never overwritten.
- If admission or role mapping needs group information from UserInfo, a lookup failure or subject mismatch asks the user to retry and preserves the stored role. A successful response with an empty group list still applies the configured membership rules.
- Discovery is lazy: an IdP outage does not block startup and is retried on the next request.
- Behind a reverse proxy, set `OIDC_REDIRECT_URL` to the external address and make sure `X-Forwarded-Proto` is correct. See [reverse-proxy.md](reverse-proxy.md).

## Out of scope

Logout does not notify the IdP (only the local session is cleared); a session stays valid up to 24 hours after the user is disabled at the IdP; no SCIM or multi-tenancy.
