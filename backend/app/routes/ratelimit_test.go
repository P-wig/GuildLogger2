package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/P-wig/GuildLogger2/backend/app/config"
	"github.com/P-wig/GuildLogger2/backend/app/session"
)

func newLimitedEcho() *echo.Echo {
	e := echo.New()
	e.HTTPErrorHandler = HTTPErrorHandler(e)
	e.IPExtractor = echo.ExtractIPDirect()
	return e
}

func ok(c echo.Context) error { return c.NoContent(http.StatusOK) }

func do(e *echo.Echo, method, path, remoteAddr string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remoteAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestLoginIsLimitedPerIP(t *testing.T) {
	e := newLimitedEcho()
	e.Use(PublicRateLimit(config.Config{RateLimitAuthPerMin: 3}))
	e.POST(routeLogin, ok)

	for i := 0; i < 3; i++ {
		if rec := do(e, "POST", routeLogin, "203.0.113.1:1000", nil); rec.Code != http.StatusOK {
			t.Fatalf("request %d: status %d, want 200", i+1, rec.Code)
		}
	}

	rec := do(e, "POST", routeLogin, "203.0.113.1:1001", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("4th request: status %d, want 429", rec.Code)
	}
	secs, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || secs < 1 || secs > 60 {
		t.Fatalf("Retry-After = %q, want whole seconds in 1..60", rec.Header().Get("Retry-After"))
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("429 body is not a single JSON document: %v", err)
	}
	if body["ok"] != false || body["error"] == "" || int(body["retryAfter"].(float64)) != secs {
		t.Fatalf("429 body = %v", body)
	}

	if rec := do(e, "POST", routeLogin, "203.0.113.2:1000", nil); rec.Code != http.StatusOK {
		t.Fatalf("a different IP was limited: status %d", rec.Code)
	}
	// A client-supplied forwarding header must not buy a fresh allowance.
	spoof := map[string]string{"X-Forwarded-For": "198.51.100.9", "X-Real-IP": "198.51.100.9"}
	if rec := do(e, "POST", routeLogin, "203.0.113.1:1002", spoof); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("spoofed X-Forwarded-For escaped the limit: status %d", rec.Code)
	}
}

func TestLimitOfZeroDisables(t *testing.T) {
	e := newLimitedEcho()
	e.Use(PublicRateLimit(config.Config{}))
	e.POST(routeLogin, ok)

	for i := 0; i < 50; i++ {
		if rec := do(e, "POST", routeLogin, "203.0.113.1:1000", nil); rec.Code != http.StatusOK {
			t.Fatalf("request %d limited although the limit is 0", i+1)
		}
	}
}

func TestEventLogLinkEndpointsAreLimitedPerIP(t *testing.T) {
	e := newLimitedEcho()
	e.Use(PublicRateLimit(config.Config{RateLimitPublicPerMin: 2}))
	e.GET(routeEventLogCheck, ok)
	e.POST(routeEventLogSend, ok)

	do(e, "GET", routeEventLogCheck, "203.0.113.1:1", nil)
	do(e, "POST", routeEventLogSend, "203.0.113.1:2", nil)
	if rec := do(e, "GET", routeEventLogCheck, "203.0.113.1:3", nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", rec.Code)
	}
}

func userGroup(e *echo.Echo, cfg config.Config) *echo.Group {
	return e.Group("/api",
		func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c echo.Context) error {
				c.Set("user", &session.Claims{DiscordID: c.Request().Header.Get("X-Test-User")})
				return next(c)
			}
		},
		ProtectedRateLimit(cfg),
	)
}

func TestWritesAreLimitedPerUserAndReadsAreNot(t *testing.T) {
	e := newLimitedEcho()
	g := userGroup(e, config.Config{RateLimitWritePerMin: 2})
	g.POST("/things", ok)
	g.GET("/things", ok)

	alice := map[string]string{"X-Test-User": "alice"}
	for i := 0; i < 2; i++ {
		if rec := do(e, "POST", "/api/things", "203.0.113.1:1", alice); rec.Code != http.StatusOK {
			t.Fatalf("write %d: status %d", i+1, rec.Code)
		}
	}
	if rec := do(e, "POST", "/api/things", "203.0.113.1:1", alice); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("3rd write: status %d, want 429", rec.Code)
	}
	for i := 0; i < 20; i++ {
		if rec := do(e, "GET", "/api/things", "203.0.113.1:1", alice); rec.Code != http.StatusOK {
			t.Fatalf("read %d limited: status %d", i+1, rec.Code)
		}
	}
	// Same IP, different user: users sharing a NAT must not share an allowance.
	if rec := do(e, "POST", "/api/things", "203.0.113.1:1", map[string]string{"X-Test-User": "bob"}); rec.Code != http.StatusOK {
		t.Fatalf("bob limited by alice's writes: status %d", rec.Code)
	}
}

func TestHeavyRoutesAreLimitedPerUserPerGuild(t *testing.T) {
	e := newLimitedEcho()
	g := userGroup(e, config.Config{RateLimitHeavyPerMin: 1})
	g.POST("/guilds/:guildId/members/sync", ok)
	g.POST("/guilds/:guildId/other", ok)

	alice := map[string]string{"X-Test-User": "alice"}
	sync := func(guild, user string) int {
		return do(e, "POST", "/api/guilds/"+guild+"/members/sync", "203.0.113.1:1", map[string]string{"X-Test-User": user}).Code
	}

	if got := sync("g1", "alice"); got != http.StatusOK {
		t.Fatalf("first sync: %d", got)
	}
	if got := sync("g1", "alice"); got != http.StatusTooManyRequests {
		t.Fatalf("second sync of the same guild: %d, want 429", got)
	}
	if got := sync("g2", "alice"); got != http.StatusOK {
		t.Fatalf("sync of another guild by the same user: %d, want 200", got)
	}
	if got := sync("g1", "bob"); got != http.StatusOK {
		t.Fatalf("sync of the same guild by another user: %d, want 200", got)
	}
	if rec := do(e, "POST", "/api/guilds/g1/other", "203.0.113.1:1", alice); rec.Code != http.StatusOK {
		t.Fatalf("an unlisted route was limited: %d", rec.Code)
	}
}

// TestLimitedRoutesAreRegistered keeps the rule table honest: a route renamed without updating it
// would otherwise lose its limit with no failure anywhere.
func TestLimitedRoutesAreRegistered(t *testing.T) {
	e := echo.New()
	g := e.Group("/api")
	RegisterAuth(e, nil, nil, "")
	RegisterEventLogRoutes(e, nil, nil, nil, nil, nil, "")
	RegisterEventsProtected(g, nil, nil, nil, nil, nil, nil)
	RegisterGuildsProtected(g, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	RegisterNotificationsProtected(g, nil, nil, nil)

	registered := map[string]bool{}
	for _, r := range e.Routes() {
		registered[r.Method+" "+r.Path] = true
	}

	want := []string{"POST " + routeLogin, "GET " + routeEventLogCheck, "POST " + routeEventLogSend}
	for k := range heavyRoutes {
		want = append(want, k)
	}
	for _, k := range want {
		if !registered[k] {
			t.Errorf("rate-limited route %q is not registered", k)
		}
	}
}
