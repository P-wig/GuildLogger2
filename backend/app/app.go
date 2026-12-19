// app/app.go
package app

import (
	"context"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	gommonlog "github.com/labstack/gommon/log"

	"github.com/P-wig/GuildLogger2/backend/app/config"
	"github.com/P-wig/GuildLogger2/backend/app/db"
	"github.com/P-wig/GuildLogger2/backend/app/discord"
	appmiddleware "github.com/P-wig/GuildLogger2/backend/app/middleware"
	"github.com/P-wig/GuildLogger2/backend/app/repositories"
	"github.com/P-wig/GuildLogger2/backend/app/routes"
	"github.com/P-wig/GuildLogger2/backend/app/scheduler"
)

const (
	minSecretKeyLength = 32
)

// CreateApp builds and configures the Echo web server instance for the backend.
//
// Responsibilities in this file:
// 1. Load runtime configuration (Mongo URI/DB, CORS origins).
// 2. Create and configure the Echo server.
// 3. Register global middleware:
//   - Panic recovery middleware.
//   - Structured request logging middleware.
//   - CORS policy for frontend access.
//
// 4. Initialize MongoDB connection and return startup error if DB is unavailable.
// 5. Register HTTP routes (currently root and health).
// 6. Return a cleanup function that gracefully closes the Mongo client.
//
// Route protection:
//
//   - Non-protected routes are accessible by anyone without a valid session.
//     Use these for public endpoints: login, OAuth callback, health checks.
//     Example: /api/auth/discord/login, /api/health
//
//   - Protected routes require a valid JWT in the Authorization header.
//     Use these for any endpoint that needs to know who the user is,
//     such as fetching user profile, listing guilds, logging events.
//     Example: /api/me, /api/guilds, /api/events
//
//     To add a new protected route, register it on the `protected` group:
//     protected.GET("/me", handler)
//     To add a new non-protected route, register it directly on `e` or an unguarded group:
//     e.GET("/health", handler)
//
// CreateApp returns:
// - *echo.Echo: the configured server instance ready to start.
// - func() error: shutdown cleanup callback for DB resource disposal.
// - error: non-nil when startup wiring (for example DB init) fails.
func CreateApp() (*echo.Echo, func() error, error) {
	cfg := config.Load()

	if err := config.ValidateOAuthConfig(cfg); err != nil {
		return nil, nil, err
	}

	e := echo.New()
	e.HTTPErrorHandler = routes.HTTPErrorHandler(e)
	// Per-IP limits are only as good as the IP: by default ignore client-supplied forwarding headers.
	if cfg.TrustProxyHeaders {
		e.IPExtractor = echo.ExtractIPFromXFFHeader()
	} else {
		e.IPExtractor = echo.ExtractIPDirect()
	}
	e.Logger.SetLevel(gommonlog.INFO)

	if len(cfg.SecretKey) < minSecretKeyLength {
		e.Logger.Warnf("SECRET_KEY is shorter than %d characters; use a long random value in production", minSecretKeyLength)
	}
	if cfg.DiscordPublicKey == "" {
		e.Logger.Warnf("DISCORD_PUBLIC_KEY is not set: every Discord interaction (slash commands and buttons) will be rejected")
	}

	if cfg.OpsToken == "" {
		e.Logger.Infof("OPS_TOKEN is not set: GET /api/internal/jobs is disabled")
	} else if len(cfg.OpsToken) < minSecretKeyLength {
		e.Logger.Warnf("OPS_TOKEN is shorter than %d characters; use a long random value", minSecretKeyLength)
	}

	e.Use(middleware.Recover())
	e.Use(middleware.RequestLoggerWithConfig(middleware.RequestLoggerConfig{
		LogURI:      true,
		LogStatus:   true,
		LogMethod:   true,
		LogRemoteIP: true,
		LogLatency:  true,
		LogError:    true,
		LogValuesFunc: func(c echo.Context, v middleware.RequestLoggerValues) error {
			if v.Error == nil || routes.IsClientError(v.Error) {
				c.Logger().Infof("method=%s uri=%s status=%d latency=%s ip=%s",
					v.Method, v.URI, v.Status, v.Latency, v.RemoteIP)
			} else {
				c.Logger().Errorf("method=%s uri=%s status=%d latency=%s ip=%s err=%v",
					v.Method, v.URI, v.Status, v.Latency, v.RemoteIP, v.Error)
			}
			return nil
		},
	}))
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins: cfg.CORSOrigins,
		AllowMethods: []string{
			http.MethodGet,
			http.MethodPost,
			http.MethodPut,
			http.MethodPatch,
			http.MethodDelete,
			http.MethodOptions,
		},
		AllowHeaders: []string{
			echo.HeaderOrigin,
			echo.HeaderContentType,
			echo.HeaderAccept,
			echo.HeaderAuthorization,
		},
		ExposeHeaders: []string{"Retry-After"},
	}))
	e.Use(routes.PublicRateLimit(cfg))

	mongoClient, database, err := db.InitMongo(cfg.MongoURI, cfg.MongoDB)
	if err != nil {
		return nil, nil, err
	}

	userRepo := repositories.NewMongoUserRepository(database)
	memberRepo := repositories.NewMongoMemberRepository(database)
	eventsRepo := repositories.NewMongoEventRepository(database)
	eventReportRepo := repositories.NewMongoEventReportRepository(database)
	guildRepo := repositories.NewMongoGuildRepository(database)

	// Ensure required user/member/event indexes exist at startup.
	idxCtx, idxCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer idxCancel()

	// EnsureIndexes is called at startup so required DB constraints and query indexes
	// are present before handling traffic. This prevents duplicate identity records
	// (user/member uniqueness) and keeps common lookups fast (for example by guildId).
	// Creating indexes is idempotent, so calling this on every startup is safe.
	if err := userRepo.EnsureIndexes(idxCtx); err != nil {
		return nil, nil, err
	}
	if err := memberRepo.EnsureIndexes(idxCtx); err != nil {
		return nil, nil, err
	}
	if err := eventsRepo.EnsureIndexes(idxCtx); err != nil {
		return nil, nil, err
	}
	if err := eventReportRepo.EnsureIndexes(idxCtx); err != nil {
		return nil, nil, err
	}
	if err := guildRepo.EnsureIndexes(idxCtx); err != nil {
		return nil, nil, err
	}

	oauthClient := discord.NewOAuthClient(
		cfg.DiscordClientID,
		cfg.DiscordClientSecret,
		cfg.DiscordAuthBaseURL,
		cfg.DiscordAPIBaseURL,
		cfg.DiscordOAuthScopes,
	)

	botClient := discord.NewBotClient(cfg.DiscordBotToken, cfg.DiscordAPIBaseURL)

	// Register bot slash commands with Discord on every startup.
	// PUT /applications/{id}/commands is a bulk overwrite — idempotent and safe to repeat.
	// A missing bot token (for example in environments without a bot configured) is
	// silently skipped. Any other failure is logged as a warning; it does not prevent
	// the server from starting.
	{
		cmdCtx, cmdCancel := context.WithTimeout(context.Background(), 15*time.Second)
		if err := botClient.RegisterGlobalCommands(cmdCtx, cfg.DiscordClientID); err != nil {
			e.Logger.Warnf("failed to register Discord slash commands: %v", err)
		} else if cfg.DiscordBotToken != "" {
			e.Logger.Infof("Discord slash commands registered (%d commands)", len(discord.BotCommands))
		}
		cmdCancel()
	}

	// eventService owns the event lifecycle shared by the Discord bot and the REST API.
	eventService := discord.NewEventService(eventsRepo, eventReportRepo, guildRepo, botClient)
	// statsService composes member activity profiles for both transports.
	statsService := discord.NewStatsService(memberRepo, guildRepo)
	// tokenService keeps stored Discord OAuth tokens usable, refreshing them on expiry.
	tokenService := discord.NewTokenService(userRepo, oauthClient)
	// notificationService sends guild-wide announcements for both transports.
	notificationService := discord.NewNotificationService(guildRepo, memberRepo, botClient)
	reminderService := discord.NewReminderService(eventsRepo, botClient)
	// memberSyncService mirrors Discord members and roles; access tiers are derived from them.
	memberSyncService := discord.NewMemberSyncService(guildRepo, memberRepo, botClient)

	// jobs is created before the routes so the health views can read its status.
	jobs := scheduler.New(e.Logger)

	// Register Discord interaction webhook.
	// POST /api/interactions handles slash command responses, modal submits, and button clicks.
	// Authenticated via Ed25519 signature (not JWT) — must be registered before the JWT group.
	interactionHandler := discord.NewInteractionHandler(guildRepo, memberRepo, eventsRepo, eventReportRepo, botClient, eventService, statsService, notificationService, cfg.DiscordPublicKey, cfg.SecretKey, cfg.AppURL)
	routes.RegisterInteractions(e, interactionHandler)

	// jwtMiddleware guards any route group that requires an authenticated session.
	// Routes registered on `protected` will reject requests without a valid JWT.
	jwtMiddleware := appmiddleware.JWTMiddleware(cfg)
	protected := e.Group("/api", jwtMiddleware, routes.ProtectedRateLimit(cfg))

	// Non-protected routes: no JWT required, accessible to anyone.
	routes.RegisterRoot(e)
	routes.RegisterHealth(e, jobs)
	routes.RegisterOps(e, jobs, cfg.OpsToken)
	routes.RegisterAuth(e, userRepo, oauthClient, cfg.SecretKey)
	routes.RegisterEventLogRoutes(e, eventsRepo, eventReportRepo, memberRepo, guildRepo, botClient, cfg.SecretKey)

	// Protected routes: JWT middleware is enforced by the `protected` group.
	// Add new authenticated endpoints here as new route files are created.
	routes.RegisterAuthProtected(protected, userRepo)
	routes.RegisterGuildsProtected(protected, guildRepo, memberRepo, eventsRepo, eventReportRepo, oauthClient, botClient, tokenService, memberSyncService, eventService)
	routes.RegisterEventsProtected(protected, eventsRepo, eventReportRepo, guildRepo, memberRepo, botClient, eventService)
	routes.RegisterMembersProtected(protected, guildRepo, memberRepo, statsService)
	routes.RegisterNotificationsProtected(protected, guildRepo, memberRepo, notificationService)

	// Background jobs run on one scheduler so they share panic isolation and one shutdown.
	// Every job runs at startup too, which resumes whatever a previous process left half-done.
	schedulerCtx, schedulerCancel := context.WithCancel(context.Background())
	for _, job := range []scheduler.Job{
		reminderService.Job(e.Logger),
		memberSyncService.Job(),
		notificationService.AnniversaryJob(e.Logger),
	} {
		if err := jobs.Register(job); err != nil {
			schedulerCancel()
			return nil, nil, err
		}
	}
	jobs.Start(schedulerCtx)

	cleanup := func() error {
		schedulerCancel()
		jobs.Wait()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return db.CloseMongo(ctx, mongoClient)
	}

	return e, cleanup, nil
}
