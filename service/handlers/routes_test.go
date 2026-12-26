package handlers_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"vocabulary_trainer/handlers"

	"github.com/go-chi/chi/v5"
)

type apiRoute struct{ method, path string }

func (r apiRoute) String() string { return r.method + " " + r.path }

// apiRoutes lists the routes that API.Register adds. chi reports the root of
// a route group with a trailing slash (/api/words/). It serves the path
// without the slash too, so the list has that form.
func apiRoutes(t *testing.T, api handlers.API) []apiRoute {
	t.Helper()
	r := chi.NewRouter()
	api.Register(r)
	var routes []apiRoute
	err := chi.Walk(r, func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes = append(routes, apiRoute{method, strings.TrimSuffix(path, "/")})
		return nil
	})
	if err != nil {
		t.Fatalf("walk routes: %v", err)
	}
	if len(routes) == 0 {
		t.Fatal("no API routes registered")
	}
	return routes
}

// Every API route has exactly one row in docs/api.md, and every row has a
// route. Method, path and parameter names must be the same.
func TestRoutes_MatchAPIDocs(t *testing.T) {
	doc, err := os.ReadFile("../../docs/api.md")
	if err != nil {
		t.Fatalf("read docs/api.md: %v", err)
	}
	documented := map[string]int{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([A-Z]+)` \\| `([^`]+)` \\| \\S").FindAllStringSubmatch(string(doc), -1) {
		documented[m[1]+" "+m[2]]++
	}
	for _, route := range apiRoutes(t, newTestAPI(openTestDB(t))) {
		switch n := documented[route.String()]; n {
		case 0:
			t.Errorf("route %s has no row in docs/api.md", route)
		case 1:
		default:
			t.Errorf("route %s has %d rows in docs/api.md", route, n)
		}
		delete(documented, route.String())
	}
	for row := range documented {
		t.Errorf("docs/api.md has a row for %s, but no such route exists", row)
	}
}

// routeRequest builds a request for a route, with "1" for each path parameter.
func routeRequest(route apiRoute, body io.Reader) *http.Request {
	return httptest.NewRequest(route.method, regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(route.path, "1"), body)
}

// Behind the auth middleware, only these routes answer without a session.
func TestRoutes_PublicRoutes(t *testing.T) {
	want := []string{
		"GET /api/auth/status",
		"GET /api/demo/cards",
		"GET /api/verify-email",
		"POST /api/demo/answer",
		"POST /api/login",
		"POST /api/register",
	}
	api := newTestAPI(openTestDB(t))
	r := newAPIRouter(api, api.Auth.Middleware)
	var public []string
	for _, route := range apiRoutes(t, api) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, routeRequest(route, nil))
		// Login answers an empty body with 400, not 401.
		if rec.Code != http.StatusUnauthorized {
			public = append(public, route.String())
		}
	}
	slices.Sort(public)
	if !slices.Equal(public, want) {
		t.Errorf("routes without a session check:\n%s\nwant:\n%s", strings.Join(public, "\n"), strings.Join(want, "\n"))
	}
}

// Each test case sets one limit to 1, uses it up with one request to one
// route, and then calls every route. The routes that answer 429 are the routes
// that share this limiter.
func TestRoutes_RateLimits(t *testing.T) {
	cases := []struct {
		name  string
		limit func(*handlers.API)
		want  []string // the first route uses up the limit
	}{
		{"auth", func(a *handlers.API) { a.AuthPerMin = 1 }, []string{
			"POST /api/login",
			"POST /api/register",
			"GET /api/verify-email",
		}},
		{"expensive", func(a *handlers.API) { a.ExpensivePerMin = 1 }, []string{
			"POST /api/change-password",
			"POST /api/components/{char}/hmm/generate-scene",
			"POST /api/sentences/generate",
			"POST /api/texts",
			"POST /api/texts/{id}/retry",
			"POST /api/translate",
			"POST /api/words/anki/import",
			"POST /api/words/anki/parse",
			"POST /api/words/upload-csv",
			"POST /api/words/{id}/hmm/generate-scene",
		}},
		{"issues", func(a *handlers.API) { a.IssuesPerMin = 1 }, []string{
			"POST /api/github/issues",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := newTestAPI(openTestDB(t))
			c.limit(&api)
			r := newAPIRouter(api, handlers.WithUserID(2))

			method, path, _ := strings.Cut(c.want[0], " ")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
			if rec.Code == http.StatusTooManyRequests {
				t.Fatalf("first request to %s: got 429", c.want[0])
			}

			var limited []string
			for _, route := range apiRoutes(t, api) {
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, routeRequest(route, nil))
				if rec.Code == http.StatusTooManyRequests {
					limited = append(limited, route.String())
				}
			}
			slices.Sort(limited)
			want := slices.Sorted(slices.Values(c.want))
			if !slices.Equal(limited, want) {
				t.Errorf("routes with status 429:\n%s\nwant:\n%s", strings.Join(limited, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

// The login limit is per IP, the limit of expensive routes is per user, and
// issue reports have a limit per user and one per IP.
func TestRoutes_RateLimitKeys(t *testing.T) {
	type client struct {
		user int
		ip   string
	}
	cases := []struct {
		path  string
		other client // the first request comes from user 2 on 10.0.0.1
		want  bool   // the other client gets a 429
	}{
		{"/api/login", client{3, "10.0.0.1"}, true},
		{"/api/login", client{2, "10.0.0.2"}, false},
		{"/api/change-password", client{2, "10.0.0.2"}, true},
		{"/api/change-password", client{3, "10.0.0.1"}, false},
		{"/api/github/issues", client{3, "10.0.0.1"}, true},
		{"/api/github/issues", client{2, "10.0.0.2"}, true},
		{"/api/github/issues", client{3, "10.0.0.2"}, false},
	}
	s := openTestDB(t)
	for _, c := range cases {
		api := newTestAPI(s)
		api.AuthPerMin, api.ExpensivePerMin, api.IssuesPerMin = 1, 1, 1
		r := newAPIRouter(api, func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				id, _ := strconv.ParseInt(r.Header.Get("X-Test-User"), 10, 64)
				handlers.WithUserID(id)(next).ServeHTTP(w, r)
			})
		})
		post := func(from client) int {
			req := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader("{}"))
			req.Header.Set("X-Test-User", strconv.Itoa(from.user))
			req.Header.Set("X-Real-IP", from.ip)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			return rec.Code
		}
		if code := post(client{2, "10.0.0.1"}); code == http.StatusTooManyRequests {
			t.Fatalf("%s: first request got 429", c.path)
		}
		if code := post(c.other); (code == http.StatusTooManyRequests) != c.want {
			t.Errorf("%s from %+v: got %d, want 429 = %v", c.path, c.other, code, c.want)
		}
	}
}

func TestRoutes_LoginLimitedAfterAuthPerMin(t *testing.T) {
	api := newTestAPI(openTestDB(t))
	api.AuthPerMin = 3
	r := newAPIRouter(api, handlers.WithUserID(0))
	for i := 1; i <= 3; i++ {
		if rec := loginReq(t, r, "me@example.de", "wrong password"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("login %d: want 401, got %d: %s", i, rec.Code, rec.Body)
		}
	}
	rec := loginReq(t, r, "me@example.de", "I learn zh")
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("login 4: want 429, got %d: %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 without a Retry-After header")
	}
}

func TestRoutes_BodyOverMaxBodyBytesFails(t *testing.T) {
	body := map[string]any{
		"zh_text":      "你好",
		"translations": map[string][]string{"en": {strings.Repeat("hi ", 100), strings.Repeat("hello ", 60)}},
	}
	for _, c := range []struct {
		maxBytes int64
		wantCode int
	}{
		{4096, http.StatusCreated},
		{512, http.StatusBadRequest},
	} {
		api := newTestAPI(openTestDB(t))
		api.MaxBodyBytes = c.maxBytes
		rec := do(t, newAPIRouter(api, handlers.WithUserID(2)), http.MethodPost, "/api/words", body)
		if rec.Code != c.wantCode {
			t.Errorf("MaxBodyBytes %d: want %d, got %d: %s", c.maxBytes, c.wantCode, rec.Code, rec.Body)
		}
	}
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Every route gets a body that is larger than all limits. No route may read
// more than its limit (plus the one byte that shows that the body is too
// large).
func TestRoutes_BodyLimits(t *testing.T) {
	api := newTestAPI(openTestDB(t))
	api.MaxBodyBytes = 1000
	api.IssueMaxBytes = 4000
	api.AnkiMaxBytes = 8000
	api.UploadCSV.MaxBytes = 16000
	api.Anki.MaxBytes = 32000
	r := newAPIRouter(api, handlers.WithUserID(2))

	// These routes must read up to exactly this limit. All other routes have
	// MaxBodyBytes, but some of them do not read the body.
	exact := map[string]int64{
		"POST /api/words":             1000,
		"POST /api/github/issues":     4000,
		"POST /api/words/anki/import": 8000,
		"POST /api/words/upload-csv":  16000,
		"POST /api/words/anki/parse":  32000,
	}
	multipart := []string{"POST /api/words/upload-csv", "POST /api/words/anki/parse"}

	for _, route := range apiRoutes(t, api) {
		start := `{"pad":"`
		if slices.Contains(multipart, route.String()) {
			start = "--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"f\"\r\n\r\n"
		}
		body := &countingReader{r: strings.NewReader(start + strings.Repeat("x", 1<<20))}
		req := routeRequest(route, body)
		if slices.Contains(multipart, route.String()) {
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if want, ok := exact[route.String()]; ok {
			if body.n != want+1 {
				t.Errorf("%s: read %d bytes of the body, want %d", route, body.n, want+1)
			}
			if rec.Code != http.StatusBadRequest && rec.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("%s: want 400 or 413, got %d: %s", route, rec.Code, rec.Body)
			}
			delete(exact, route.String())
		} else if body.n > api.MaxBodyBytes+1 {
			t.Errorf("%s: read %d bytes of the body, want at most %d", route, body.n, api.MaxBodyBytes+1)
		}
	}
	for route := range exact {
		t.Errorf("route %s does not exist", route)
	}
}
