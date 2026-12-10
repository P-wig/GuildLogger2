package routes

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/P-wig/GuildLogger2/backend/app/discord"
	"github.com/P-wig/GuildLogger2/backend/app/repositories"
	"github.com/P-wig/GuildLogger2/backend/app/session"
	"github.com/labstack/echo/v4"
)

const (
	maxLogParticipants = 500
	// Event summaries are mirrored into a Discord embed field, which caps out near 4096.
	maxLogSummaryRunes = 4000
)

// guildMemberIDs returns the Discord IDs of every synced member of the guild.
func guildMemberIDs(ctx context.Context, memberRepo repositories.MemberRepository, guildID string) (map[string]struct{}, error) {
	members, err := memberRepo.FindByGuildID(ctx, guildID)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]struct{}, len(members))
	for _, m := range members {
		ids[m.DiscordID] = struct{}{}
	}
	return ids, nil
}

// sanitizeParticipants trims and de-duplicates ids, keeping only those in allowed. It also
// reports how many distinct ids were rejected. The result is never nil.
func sanitizeParticipants(ids []string, allowed map[string]struct{}) (kept []string, rejected int) {
	kept = make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if _, ok := allowed[id]; !ok {
			rejected++
			continue
		}
		kept = append(kept, id)
	}
	return kept, rejected
}

// validateManualLogInput checks a moderator-submitted log against the guild roster, so a log
// cannot credit hosting or attendance to people who are not in the guild or flood a report.
// carriedOver lists IDs already on the log being edited: they stay valid even if the person
// has since left the guild, otherwise historical logs could not be corrected.
// It returns the cleaned participants, or a user-facing problem description.
func validateManualLogInput(
	ctx context.Context,
	memberRepo repositories.MemberRepository,
	guildID, callerID, hostID, summary string,
	participantIDs, carriedOver []string,
) (participants []string, problem string, err error) {
	if utf8.RuneCountInString(summary) > maxLogSummaryRunes {
		return nil, fmt.Sprintf("summary must be at most %d characters", maxLogSummaryRunes), nil
	}
	if len(participantIDs) > maxLogParticipants {
		return nil, fmt.Sprintf("at most %d participants are allowed", maxLogParticipants), nil
	}
	allowed, err := guildMemberIDs(ctx, memberRepo, guildID)
	if err != nil {
		return nil, "", err
	}
	for _, id := range carriedOver {
		allowed[id] = struct{}{}
	}
	participants, rejected := sanitizeParticipants(participantIDs, allowed)
	if rejected > 0 {
		return nil, "participantIds must all be synced members of this guild", nil
	}
	if _, ok := allowed[hostID]; !ok && hostID != callerID {
		return nil, "hostDiscordId must be a synced member of this guild", nil
	}
	return participants, "", nil
}

// RegisterEventLogRoutes mounts the public event-log token endpoints.
// These routes do NOT require a JWT session — they are protected by the
// one-time signed event-log token instead.
func RegisterEventLogRoutes(
	e *echo.Echo,
	eventRepo repositories.EventRepository,
	eventReportRepo repositories.EventReportRepository,
	memberRepo repositories.MemberRepository,
	guildRepo repositories.GuildRepository,
	botClient *discord.BotClient,
	secretKey string,
) {
	e.GET("/api/event-log/validate", validateEventLogHandler(eventRepo, eventReportRepo, memberRepo, secretKey))
	e.POST("/api/event-log/submit", submitEventLogHandler(eventRepo, eventReportRepo, memberRepo, guildRepo, botClient, secretKey))
}

// eventLogMemberRow is the minimal member data returned to the log-event form.
type eventLogMemberRow struct {
	DiscordID  string `json:"discordId"`
	Username   string `json:"username"`
	AvatarHash string `json:"avatarHash"`
}

// validateEventLogHandler validates a token and returns event/member data for the log form.
// GET /api/event-log/validate?token=<jwt>
//
// Success:  { ok: true, event, preSelectedIds, members }
// Blocked:  { ok: false, reason: "expired" | "not_found" | "already_submitted" }
func validateEventLogHandler(
	eventRepo repositories.EventRepository,
	eventReportRepo repositories.EventReportRepository,
	memberRepo repositories.MemberRepository,
	secretKey string,
) echo.HandlerFunc {
	return func(c echo.Context) error {
		tokenStr := strings.TrimSpace(c.QueryParam("token"))
		if tokenStr == "" {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{
				"ok": false, "reason": "missing_token",
			})
		}

		claims, err := session.VerifyEventLog(tokenStr, secretKey)
		if err != nil {
			c.Logger().Warnf("event-log validate: JWT error: %v", err)
			return c.JSON(http.StatusOK, map[string]interface{}{
				"ok": false, "reason": "expired",
			})
		}

		ctx := c.Request().Context()

		// Verify the event still exists and belongs to the correct guild.
		event, err := eventRepo.FindByID(ctx, claims.EventID)
		if err != nil || event == nil || event.GuildID != claims.GuildID {
			return c.JSON(http.StatusOK, map[string]interface{}{
				"ok": false, "reason": "not_found",
			})
		}

		// Block if a report already exists (idempotency guard).
		existing, _ := eventReportRepo.FindByEventID(ctx, claims.EventID)
		if existing != nil {
			return c.JSON(http.StatusOK, map[string]interface{}{
				"ok": false, "reason": "already_submitted",
			})
		}

		// Fetch the guild member list so the form can display a participant picker.
		summaries, err := memberRepo.FindSummariesByGuildID(ctx, claims.GuildID)
		if err != nil {
			summaries = []repositories.MemberSummary{}
		}
		members := make([]eventLogMemberRow, 0, len(summaries))
		for _, m := range summaries {
			members = append(members, eventLogMemberRow{
				DiscordID:  m.DiscordID,
				Username:   m.Username,
				AvatarHash: m.AvatarHash,
			})
		}

		return c.JSON(http.StatusOK, map[string]interface{}{
			"ok":             true,
			"event":          event,
			"preSelectedIds": preSelectedIDs(event),
			"members":        members,
		})
	}
}

// submitEventLogHandler creates an EventReport and deletes the source event.
// POST /api/event-log/submit
// Body: { token, summary, participantIds }
//
// Success:  { ok: true }
// Blocked:  { ok: false, reason: "expired" | "not_found" | "already_submitted" }
func submitEventLogHandler(
	eventRepo repositories.EventRepository,
	eventReportRepo repositories.EventReportRepository,
	memberRepo repositories.MemberRepository,
	guildRepo repositories.GuildRepository,
	botClient *discord.BotClient,
	secretKey string,
) echo.HandlerFunc {
	return func(c echo.Context) error {
		var in struct {
			Token          string   `json:"token"`
			Summary        string   `json:"summary"`
			ParticipantIDs []string `json:"participantIds"`
		}
		if err := c.Bind(&in); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{
				"ok": false, "error": "invalid request body",
			})
		}

		claims, err := session.VerifyEventLog(in.Token, secretKey)
		if err != nil {
			return c.JSON(http.StatusUnauthorized, map[string]interface{}{
				"ok": false, "reason": "expired",
			})
		}

		ctx := c.Request().Context()

		// Re-validate event state to prevent replay on deleted events.
		event, err := eventRepo.FindByID(ctx, claims.EventID)
		if err != nil || event == nil || event.GuildID != claims.GuildID {
			return c.JSON(http.StatusNotFound, map[string]interface{}{
				"ok": false, "reason": "not_found",
			})
		}

		// Idempotency: reject if a report was already created.
		existing, _ := eventReportRepo.FindByEventID(ctx, claims.EventID)
		if existing != nil {
			return c.JSON(http.StatusConflict, map[string]interface{}{
				"ok": false, "reason": "already_submitted",
			})
		}

		summary := strings.TrimSpace(in.Summary)
		if summary == "" {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{
				"ok": false, "error": "summary is required",
			})
		}

		if utf8.RuneCountInString(summary) > maxLogSummaryRunes || len(in.ParticipantIDs) > maxLogParticipants {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{
				"ok": false, "error": "summary or participant list is too large",
			})
		}

		// Voice-roster guests who are not synced members have no profile to credit, so they are
		// dropped rather than polluting the leaderboard with unknown IDs.
		allowed, err := guildMemberIDs(ctx, memberRepo, claims.GuildID)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]interface{}{
				"ok": false, "error": "database error",
			})
		}
		participants, _ := sanitizeParticipants(in.ParticipantIDs, allowed)

		report := &repositories.EventReport{
			EventID:              claims.EventID,
			GuildID:              claims.GuildID,
			HostDiscordID:        claims.HostDiscordID,
			EventType:            event.EventType,
			EventDate:            event.ScheduledAt,
			ParticipantIDs:       participants,
			Summary:              summary,
			SubmittedAt:          time.Now().UTC(),
			SubmittedByDiscordID: claims.HostDiscordID,
		}

		if err := eventReportRepo.Create(ctx, report); err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]interface{}{
				"ok": false, "error": "failed to save event log",
			})
		}

		// Post embed to the configured logs channel in the background.
		capturedReport := report
		capturedLogger := c.Logger()
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			guild, gErr := guildRepo.FindByGuildID(bgCtx, capturedReport.GuildID)
			if gErr != nil || guild == nil {
				return
			}
			syncEventLogEmbed(bgCtx, capturedLogger, guild.EventConfig.LogsChannelID, eventReportRepo, botClient, capturedReport)
		}()

		return c.JSON(http.StatusOK, map[string]interface{}{"ok": true})
	}
}

// buildEventLogEmbed constructs the Discord embed posted to the guild's logs channel.
// EventType is read from the report itself, so the embed survives deletion of the source
// event and looks the same whether the log came from the bot or the dashboard.
func buildEventLogEmbed(report *repositories.EventReport) discord.Embed {
	mentions := make([]string, len(report.ParticipantIDs))
	for i, id := range report.ParticipantIDs {
		mentions[i] = "<@" + id + ">"
	}
	participantValue := strings.Join(mentions, " ")
	if participantValue == "" {
		participantValue = "_(none recorded)_"
	}
	if len(participantValue) > 1024 {
		participantValue = participantValue[:1021] + "…"
	}

	title := "Event Log"
	fields := make([]discord.EmbedField, 0, 5)
	if report.EventType != "" {
		title = report.EventType
		fields = append(fields, discord.EmbedField{Name: "Event Type", Value: report.EventType, Inline: true})
	}
	fields = append(fields,
		discord.EmbedField{Name: "Date", Value: report.EventDate.UTC().Format("January 2, 2006"), Inline: true},
		discord.EmbedField{Name: "Host", Value: "<@" + report.HostDiscordID + ">", Inline: true},
		discord.EmbedField{Name: "Summary", Value: report.Summary},
		discord.EmbedField{Name: fmt.Sprintf("Participants (%d)", len(report.ParticipantIDs)), Value: participantValue},
	)

	return discord.Embed{
		Title:  title,
		Color:  0x5865F2, // Discord blurple
		Fields: fields,
		Footer: &discord.EmbedFooter{
			Text: "Logged " + report.SubmittedAt.UTC().Format("Jan 2, 2006 15:04 UTC"),
		},
	}
}

// syncEventLogEmbed upserts the report's embed in the logs channel: it edits the existing
// message when one is known and reposts otherwise, storing the new message reference.
func syncEventLogEmbed(
	ctx context.Context,
	logger echo.Logger,
	channelID string,
	reportRepo repositories.EventReportRepository,
	botClient *discord.BotClient,
	report *repositories.EventReport,
) {
	if channelID == "" || report == nil {
		return
	}
	embed := buildEventLogEmbed(report)

	if report.LogsChannelID == channelID && report.LogsMessageID != "" {
		err := botClient.EditMessage(ctx, channelID, report.LogsMessageID, "", []discord.Embed{embed}, nil)
		if err == nil {
			return
		}
		logger.Warnf("event-log sync: edit failed for %s/%s, reposting: %v", channelID, report.LogsMessageID, err)
	}

	msgID, err := botClient.PostEmbedMessage(ctx, channelID, "", []discord.Embed{embed}, nil)
	if err != nil {
		logger.Errorf("event-log sync: post to %s failed: %v", channelID, err)
		return
	}
	if report.ID == "" {
		return
	}
	if err := reportRepo.SetLogMessageRef(ctx, report.ID, channelID, msgID); err != nil {
		logger.Errorf("event-log sync: failed to save message ref for %s: %v", report.ID, err)
		return
	}
	report.LogsChannelID = channelID
	report.LogsMessageID = msgID
}

// preSelectedIDs returns the best available participant list for the event log form.
// Voice channel members captured at event-end are used when available; otherwise
// the RSVP attending list is returned as the default selection.
func preSelectedIDs(event *repositories.Event) []string {
	if len(event.VoiceMemberIDs) > 0 {
		return event.VoiceMemberIDs
	}
	if event.AttendingIDs != nil {
		return event.AttendingIDs
	}
	return []string{}
}
