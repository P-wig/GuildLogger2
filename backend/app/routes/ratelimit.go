package routes

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/P-wig/GuildLogger2/backend/app/config"
	"github.com/P-wig/GuildLogger2/backend/app/ratelimit"
	"github.com/P-wig/GuildLogger2/backend/app/session"
)

const rateLimitWindow = time.Minute

// Route patterns exactly as Echo reports them from c.Path(). A test checks each one is a real
// route, so a rename cannot silently turn its limit off.
const (
	routeLogin         = "/api/auth/discord/login"
	routeEventLogCheck = "/api/event-log/validate"
	routeEventLogSend  = "/api/event-log/submit"
)

// heavyRoutes call Discord or message many members per request.
var heavyRoutes = map[string]bool{
	"POST /api/guilds/:guildId/members/sync":            true,
	"POST /api/events/:eventId/mod-mail":                true,
	"POST /api/notifications/members/anniversaries/run": true,
}

// rateRule limits the requests it matches. Each rule owns its limiter, so one route's traffic
// never uses up another's allowance.
type rateRule struct {
	match   func(method, path string) bool
	key     func(c echo.Context) string
	limiter *ratelimit.Limiter
}

func newRule(perMin int, match func(method, path string) bool, key func(c echo.Context) string) (rateRule, bool) {
	if perMin <= 0 {
		return rateRule{}, false
	}
	return rateRule{match: match, key: key, limiter: ratelimit.New(perMin, rateLimitWindow)}, true
}

func isWrite(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func ipKey(c echo.Context) string { return c.RealIP() }

// userKey identifies the signed-in user, or the IP if the JWT middleware has not run.
func userKey(c echo.Context) string {
	if claims, ok := c.Get("user").(*session.Claims); ok && claims != nil {
		return claims.DiscordID
	}
	return c.RealIP()
}

// userTargetKey is the user plus what they are acting on, so working on one guild does not
// block the same user from another. Path parameters carry the target; the notification run
// routes take the guild from the body, so they are limited per user.
func userTargetKey(c echo.Context) string {
	var b strings.Builder
	b.WriteString(userKey(c))
	for _, name := range c.ParamNames() {
		b.WriteByte('|')
		b.WriteString(c.Param(name))
	}
	return b.String()
}

// PublicRateLimit limits unauthenticated endpoints per client IP. Register it with e.Use.
func PublicRateLimit(cfg config.Config) echo.MiddlewareFunc {
	var rules []rateRule
	if r, ok := newRule(cfg.RateLimitAuthPerMin, func(m, p string) bool {
		return m == http.MethodPost && p == routeLogin
	}, ipKey); ok {
		rules = append(rules, r)
	}
	if r, ok := newRule(cfg.RateLimitPublicPerMin, func(m, p string) bool {
		return (m == http.MethodGet && p == routeEventLogCheck) || (m == http.MethodPost && p == routeEventLogSend)
	}, ipKey); ok {
		rules = append(rules, r)
	}
	return rateLimit(rules)
}

// ProtectedRateLimit limits the JWT-guarded API per user. Register it on the group after the
// JWT middleware so it can tell users apart.
func ProtectedRateLimit(cfg config.Config) echo.MiddlewareFunc {
	var rules []rateRule
	if r, ok := newRule(cfg.RateLimitWritePerMin, func(m, _ string) bool { return isWrite(m) }, userKey); ok {
		rules = append(rules, r)
	}
	if r, ok := newRule(cfg.RateLimitHeavyPerMin, func(m, p string) bool { return heavyRoutes[m+" "+p] }, userTargetKey); ok {
		rules = append(rules, r)
	}
	return rateLimit(rules)
}

func rateLimit(rules []rateRule) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			method, path := c.Request().Method, c.Path()
			for _, r := range rules {
				if !r.match(method, path) {
					continue
				}
				if ok, wait := r.limiter.Allow(r.key(c)); !ok {
					secs := int(math.Ceil(wait.Seconds()))
					c.Response().Header().Set("Retry-After", strconv.Itoa(secs))
					return apiErrWith(http.StatusTooManyRequests, map[string]interface{}{
						"ok":         false,
						"error":      "too many requests, try again in " + strconv.Itoa(secs) + "s",
						"retryAfter": secs,
					})
				}
			}
			return next(c)
		}
	}
}
