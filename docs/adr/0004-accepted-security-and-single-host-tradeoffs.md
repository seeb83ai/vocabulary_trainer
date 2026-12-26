# ADR-0004: Accepted security and single-host trade-offs

## Status

Accepted. Trade-off 2 no longer applies: the app now has server-side sessions. Trade-off 1 now covers only `hmm_scenes`.

## Context

ADR-0003 moved the app from single-user self-hosted to a multi-tenant shared hosted instance. That shift forced several security and architecture decisions where the pragmatic choice carries a known, bounded downside. This ADR records those deliberate trade-offs in one place so they are not re-litigated, and so a future reader does not mistake any of them for an oversight or a bug.

Each trade-off below was verified against the current code at the time of writing.

## Decision

We accept trade-offs 1, 3 and 4. Trade-off 2 stays in the list, so that the numbers do not change.

### 1. Handler-enforced isolation for `hmm_scenes`

The `hmm_scenes` table is keyed only by `word_id` (`hmm_scenes.word_id INTEGER PRIMARY KEY REFERENCES words(id) ON DELETE CASCADE`, see `service/db/migrate/v13.go`). It has no `user_id` column.

The handler layer enforces the isolation: a request must first resolve the word with the user-scoped `GetWordByID` before it reads or writes a scene. `words` belongs to a `user_id`, so a user cannot reach the scenes of another user.

This was reviewed and is **not exploitable**. It is only a gap in defense in depth. The accepted downside is that the rows do not protect themselves: a new query path that reads `hmm_scenes` without the ownership check could leak data. We accept this and do not add a `user_id` column to a table that is always accessed through an already-scoped word.

The `confusion_pairs` table was part of this trade-off. It has a `user_id` column since migration `v20260802103000`, and its queries filter by it. The scenes of components (`component_hmm_scenes`) also have a `user_id`.

### 2. Session revocation (no longer a trade-off)

This ADR first accepted stateless signed session tokens, which the server could not revoke one by one. Migration `v20261106120000` replaced them with server-side sessions (`service/db/sessions.go`):

- The cookie holds a random token. The `sessions` table stores only its SHA-256.
- **Logout** deletes this session. A copy of the cookie stops working.
- **Password change** deletes all sessions of the user.

One small trade-off is left. The server caches a valid session in memory for 10 seconds (`sessionCacheTTL` in `service/handlers/auth.go`). Logout and password change clear this cache, but only in their own process. This depends on the single instance of trade-off 4. See [Sessions](../configuration.md#sessions).

### 3. Email-keyed account lockout (no IP-scoped backoff)

Brute-force protection on login is keyed by account. After `MaxFailedLogins` (5) consecutive wrong-password attempts, the account is locked for `LockoutDuration` (15 minutes); a successful login resets the counter (`service/handlers/auth.go`). The failure counter and lock are stored against `user.ID`, resolved from the submitted email.

General per-IP rate limiting still applies to the login endpoint via the in-memory token-bucket limiter (`service/handlers/ratelimit.go`, `IPKey`), but there is **no IP-scoped exponential backoff** dedicated to failed logins.

The accepted downsides:
- An attacker who knows a victim's email can deliberately lock that account (a denial-of-service against one user) by submitting wrong passwords.
- A single source IP spreading attempts across many accounts is governed only by the general rate limiter, not by a failed-login-specific IP backoff.

We accept this because account-keyed lockout is the right primitive for protecting a specific account's password, and the generic IP rate limiter already caps overall request volume from one source. Adding IP-scoped login backoff is a possible future enhancement, not a current requirement.

### 4. Single-instance assumption: in-memory reset of the daily new-word cap

The daily new-word cap comes from the user settings. A user can reset it for the rest of the UTC day. This reset is kept in process memory: `Store.capResets` (`service/db/pacing.go`) holds one entry per user, guarded by the mutex `capResetsMu`. The state is per-process. It is not shared across instances and not stored in the database, so a restart removes it.

The accepted assumption: the server runs as a **single instance**. Running two or more instances behind a load balancer would give each its own cap resets, so the cap of a user would depend on the instance that gets the request. This matches the single-host deployment model (one systemd unit, one SQLite file with `SetMaxOpenConns(1)` and WAL — see `deploy/vocab-trainer.service`).

We accept this rather than introducing a distributed or persistent cap reset, because horizontal scaling is out of scope for the current deployment.

## Consequences

- Trade-offs 1, 3 and 4 are **decisions, not defects**. Do not "fix" them speculatively; reopen this ADR if the deployment model changes.
- New code that reads `hmm_scenes` **must** first validate word ownership through the handler-layer `GetWordByID` path. Do not add direct, unscoped query paths to this table.
- New queries on `confusion_pairs` must filter by `user_id`.
- Account lockout protects passwords but enables targeted account-level DoS via known emails; IP-scoped login backoff is deferred.
- The app assumes a single running instance. Before a move to multiple instances, revisit all state in memory: the resets of the daily new-word cap, the session cache, the settings cache and the rate limiters.
