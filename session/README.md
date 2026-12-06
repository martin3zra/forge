# session

Server-side sessions with a pluggable store, CSRF protection, and flash/error bags. Integrates with Inertia (`gonertia`).

## Setup

```go
store := session.NewDatabaseStore(db) // *playsql.DB; requires a "sessions" table
mgr := session.NewSessionManager(
    store,
    1*time.Hour,    // gc interval
    2*time.Hour,    // idle expiration
    24*time.Hour,   // absolute expiration
    "forge_session",// cookie name
    "",             // domain
    true,           // secure
    true,           // httpOnly
)

handler = mgr.Handle(next) // middleware: starts session, enforces CSRF, persists on response
```

`NewSessionManager` spawns a background goroutine that GCs expired sessions on the gc interval.

`secure` marks the session cookie `Secure` on every response, whether or not the request reached the app over TLS — so it holds behind a TLS-terminating proxy (e.g. `tailscale serve`), where the app only sees plain HTTP. Pass `false` for local HTTP development.

## Middleware behavior (`Handle`)

- Loads the session from the cookie (or creates a fresh one) and attaches it to the request context under `SessionContextKey{}`.
- On `POST/PUT/PATCH/DELETE`, verifies the CSRF token from the `csrf_token` form field, the `X-CSRF-Token` header or the `X-XSRF-TOKEN` header (any one matching passes; constant-time compare). A mismatch → `419` with `{"code":"csrf_mismatch","status":419}` (`session.StatusCSRFMismatch`); the session is saved and the response carries the current token, so the client can retry once.
- Every response sets a readable `XSRF-TOKEN` cookie (`session.XSRFCookieName`) with the session's current token. Inertia's HTTP client sends it back as `X-XSRF-TOKEN`, so tabs keep working after the token rotates in another tab.
- Writes the session cookie and persists the session after the handler runs.

## Working with a session

```go
s := session.GetSession(r) // panics if no session in context (i.e. middleware not mounted)
s.Put("key", value)
v := s.Get("key")
s.Flash("status", "saved")      // one-request flash
s.Errors("field", "message")    // error bag
s.FormErrors(errorBag)          // merge a foundation.ErrorBag
s.ClearErrors()
```

## Lifecycle helpers

- `ReGenerate(r, user, attrs)` — rotate the session id + CSRF token on login, store the user.
- `Invalidate(r)` — rotate and clear the user on logout.
- `Migrate(session)` — low-level id/token rotation.
- `AgeFlash(session)` — clear flash/errors and persist.

## Custom store

Implement the unexported `SessionStore` interface (`read`, `write`, `destroy`, `gc`) within the `session` package, modeled on `DatabaseStore` in `database.go`.
