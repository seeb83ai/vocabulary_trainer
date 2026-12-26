Add a new HTTP endpoint to vocabulary_trainer following the project conventions.

Work through these steps **in order**:

1. **Models** — If the endpoint needs new request/response types, add structs to `service/models/models.go`. Reuse existing structs where possible.

2. **DB layer** — Add the required Store method(s) to `service/db/db.go`. All SQL goes here and nowhere else. Remember:
   - Scan datetime columns as `string`, parse with `parseDateTime()`
   - Call `rows.Close()` before any follow-up query in the same function

3. **DB test** — Add a unit test in the corresponding `service/db/<domain>_test.go` file using an in-memory SQLite DB (`db.Open(":memory:")`).

4. **Handler** — Add the handler function in the appropriate `service/handlers/*.go` file. Use the shared helpers from `words.go`:
   - `writeJSON(w, status, payload)` for success responses
   - `writeError(w, status, "message")` for errors (JSON shape: `{"error":"..."}`)
   - `parseID(r)` to extract `{id}` from the URL
   - Status codes: `400` bad/missing input · `404` not found · `500` DB/IO failure · `503` feature not configured

5. **Route** — Register the route in `API.Register` (`service/handlers/routes.go`). The server and `newRouter()` in the handler tests both use it. Give an expensive route `r.With(expensiveLimit)` and add it to `TestRoutes_RateLimits` in `routes_test.go`. A new handler type also needs a field in `API`, a value in `service/main.go` and a value in `newTestAPI()` (`router_test.go`).

6. **API docs** — Add one row for the route to the table in `docs/api.md`. `TestRoutes_MatchAPIDocs` fails without it.

7. **Handler test** — Add an integration test in the corresponding `service/handlers/<domain>_test.go` file.

8. **Verify** — Run `cd service && go test ./... -count=1` and confirm all tests pass.

9. **Feature docs** — If this endpoint changes user-visible behaviour, update the matching `docs/*.md` file.
