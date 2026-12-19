// backend/app/config/config.go
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	MongoURI            string
	MongoDB             string
	CORSOrigins         []string
	Port                string
	DiscordBotToken     string
	DiscordClientID     string
	DiscordClientSecret string
	DiscordRedirectURI  string
	SecretKey           string
	DiscordAuthBaseURL  string
	DiscordAPIBaseURL   string
	DiscordOAuthScopes  []string
	DiscordPublicKey    string
	// OpsToken guards GET /api/internal/jobs. Empty disables that endpoint.
	OpsToken string
	// AppURL is the base URL of the frontend application, used to generate browser links.
	// Defaults to http://localhost:5173 in development.
	AppURL string
	// TrustProxyHeaders takes the client IP from X-Forwarded-For. Enable only behind a reverse
	// proxy that sets it; otherwise clients can spoof the header to dodge per-IP rate limits.
	TrustProxyHeaders bool
	// Requests allowed per minute; 0 disables that limit.
	RateLimitAuthPerMin   int // POST /api/auth/discord/login, per IP
	RateLimitPublicPerMin int // event-log link endpoints, per IP
	RateLimitWritePerMin  int // every non-GET request on the JWT-guarded API, per user
	RateLimitHeavyPerMin  int // sync, mod-mail and notification runs, per user per target
}

func Load() Config {
	_ = godotenv.Load()

	origins := strings.Split(os.Getenv("CORS_ORIGINS"), ",")
	if len(origins) == 0 || (len(origins) == 1 && strings.TrimSpace(origins[0]) == "") {
		origins = []string{"http://localhost:5173"}
	}

	scopesRaw := os.Getenv("DISCORD_OAUTH_SCOPES")
	if strings.TrimSpace(scopesRaw) == "" {
		scopesRaw = "identify guilds"
	}

	return Config{
		MongoURI:            getenv("MONGO_URI", "mongodb://localhost:27017"),
		MongoDB:             getenv("MONGO_DB", "guildlogger"),
		CORSOrigins:         trimAll(origins),
		Port:                getenv("PORT", "5001"),
		DiscordBotToken:     getenv("DISCORD_BOT_TOKEN", ""),
		DiscordClientID:     getenv("DISCORD_CLIENT_ID", ""),
		DiscordClientSecret: getenv("DISCORD_CLIENT_SECRET", ""),
		DiscordRedirectURI:  getenv("DISCORD_REDIRECT_URI", ""),
		SecretKey:           getenv("SECRET_KEY", ""),
		DiscordAuthBaseURL:  getenv("DISCORD_AUTH_BASE_URL", "https://discord.com/api/oauth2"),
		DiscordAPIBaseURL:   getenv("DISCORD_API_BASE_URL", "https://discord.com/api/v10"),
		DiscordOAuthScopes:  trimAll(strings.Split(scopesRaw, " ")),
		DiscordPublicKey:    getenv("DISCORD_PUBLIC_KEY", ""),
		OpsToken:            getenv("OPS_TOKEN", ""),
		AppURL:              getenv("APP_URL", "http://localhost:5173"),

		TrustProxyHeaders:     getenv("TRUST_PROXY_HEADERS", "") == "true",
		RateLimitAuthPerMin:   getenvInt("RATE_LIMIT_AUTH_PER_MIN", 10),
		RateLimitPublicPerMin: getenvInt("RATE_LIMIT_PUBLIC_PER_MIN", 30),
		RateLimitWritePerMin:  getenvInt("RATE_LIMIT_WRITE_PER_MIN", 60),
		RateLimitHeavyPerMin:  getenvInt("RATE_LIMIT_HEAVY_PER_MIN", 5),
	}
}

// ValidateOAuthConfig returns an error if any required Discord OAuth value is missing.
// Call this at startup before registering auth routes.
func ValidateOAuthConfig(cfg Config) error {
	missing := []string{}
	if cfg.DiscordClientID == "" {
		missing = append(missing, "DISCORD_CLIENT_ID")
	}
	if cfg.DiscordClientSecret == "" {
		missing = append(missing, "DISCORD_CLIENT_SECRET")
	}
	if cfg.DiscordRedirectURI == "" {
		missing = append(missing, "DISCORD_REDIRECT_URI")
	}
	if cfg.SecretKey == "" {
		missing = append(missing, "SECRET_KEY")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required OAuth config: %s", strings.Join(missing, ", "))
	}
	return nil
}

func getenv(k, d string) string {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return d
	}
	return v
}

// getenvInt falls back to the default for an unset, malformed or negative value, so a typo
// leaves the default limit in force instead of silently removing it.
func getenvInt(k string, d int) int {
	v, err := strconv.Atoi(getenv(k, ""))
	if err != nil || v < 0 {
		return d
	}
	return v
}

func trimAll(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
