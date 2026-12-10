package routes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/P-wig/GuildLogger2/backend/app/discord"
	"github.com/P-wig/GuildLogger2/backend/app/repositories"
	"github.com/labstack/echo/v4"
)

type runAnniversaryPayload struct {
	GuildID string `json:"guildId"`
}

// RegisterNotificationsProtected registers all notification job routes on the JWT-guarded group.
func RegisterNotificationsProtected(g *echo.Group, guildRepo repositories.GuildRepository, memberRepo repositories.MemberRepository, botClient *discord.BotClient, eventRepo repositories.EventRepository, notifications *discord.NotificationService) {
	g.POST("/notifications/members/anniversaries/run", runAnniversaryNotificationsHandler(guildRepo, memberRepo, notifications))
	g.POST("/notifications/events/reminders/run", runEventRemindersHandler(guildRepo, eventRepo, memberRepo, botClient))
}

func runAnniversaryNotificationsHandler(guildRepo repositories.GuildRepository, memberRepo repositories.MemberRepository, notifications *discord.NotificationService) echo.HandlerFunc {
	return func(c echo.Context) error {
		var in runAnniversaryPayload
		if err := c.Bind(&in); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "invalid request body"})
		}
		in.GuildID = strings.TrimSpace(in.GuildID)

		// This makes the bot post into the guild's channel, so it is a moderator action.
		guild, _, resp := authorizeGuild(c, guildRepo, memberRepo, in.GuildID, tierModerator)
		if resp != nil {
			return resp
		}

		result, err := notifications.RunAnniversaries(c.Request().Context(), guild)
		switch {
		case err == nil:
		case errors.Is(err, discord.ErrNoNotificationChannel):
			return c.JSON(http.StatusUnprocessableEntity, map[string]interface{}{"ok": false, "error": err.Error()})
		case errors.Is(err, discord.ErrMilestonesDisabled),
			errors.Is(err, discord.ErrNoAnniversaryYears),
			errors.Is(err, discord.ErrAnniversaryAlreadyRan):
			return c.JSON(http.StatusOK, map[string]interface{}{"ok": true, "notified": 0, "skipped": err.Error()})
		default:
			c.Logger().Errorf("anniversary run %s: %v", in.GuildID, err)
			return c.JSON(http.StatusInternalServerError, map[string]interface{}{"ok": false, "error": "failed to run anniversary notifications"})
		}

		return c.JSON(http.StatusOK, map[string]interface{}{
			"ok":       true,
			"notified": len(result.Notified),
			"members":  result.Notified,
			"failed":   result.Failed,
		})
	}
}

// StartReminderScheduler launches a background goroutine that fires reminder DMs
// once per hour, aligned to the top of the clock hour. If the server starts at
// 12:50, the first fire is at 13:00; subsequent fires are at 14:00, 15:00, …
// This ensures an 8 pm event is always caught at the 7 pm tick, not at 7:50.
// ctx cancellation stops the goroutine cleanly on server shutdown.
func StartReminderScheduler(ctx context.Context, eventRepo repositories.EventRepository, botClient *discord.BotClient, logger echo.Logger) {
	go func() {
		// Sleep until the top of the next clock hour.
		now := time.Now()
		nextHour := now.Truncate(time.Hour).Add(time.Hour)
		initial := time.NewTimer(nextHour.Sub(now))
		defer initial.Stop()
		logger.Infof("reminder scheduler: first fire at %s", nextHour.Format("15:04:05 UTC"))

		select {
		case <-ctx.Done():
			return
		case <-initial.C:
		}

		// Fire immediately at the top of the first hour, then every hour.
		fireRemindersOnce(ctx, eventRepo, botClient, logger)
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				fireRemindersOnce(ctx, eventRepo, botClient, logger)
			}
		}
	}()
}

// fireRemindersOnce runs one reminder pass: queries for events starting in the
// next hour that have maybe RSVPs and sends DMs to their MaybeIDs. Called by both
// the scheduler and
// the manual HTTP trigger.
func fireRemindersOnce(ctx context.Context, eventRepo repositories.EventRepository, botClient *discord.BotClient, logger echo.Logger) {
	bgCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	now := time.Now().UTC()
	events, err := eventRepo.FindUpcomingForReminders(bgCtx, now, now.Add(time.Hour))
	if err != nil {
		logger.Errorf("reminder scheduler: query failed: %v", err)
		return
	}
	for _, event := range events {
		for _, discordID := range event.MaybeIDs {
			msg := fmt.Sprintf(
				"⏰ Reminder: The **%s** event starts <t:%d:R>! Don't forget to update your RSVP if your plans have changed.",
				event.Title, event.ScheduledAt.Unix(),
			)
			if err := botClient.SendDMToUser(bgCtx, discordID, msg); err != nil {
				logger.Errorf("reminder scheduler: DM to %s failed: %v", discordID, err)
			}
		}
		if err := eventRepo.MarkReminderSent(bgCtx, event.ID, now); err != nil {
			logger.Errorf("reminder scheduler: MarkReminderSent %s: %v", event.ID, err)
		}
	}
	if len(events) > 0 {
		logger.Infof("reminder scheduler: sent reminders for %d event(s)", len(events))
	}
}

// runEventRemindersHandler sends DM reminders to "maybe" attendees for the caller's guild's
// events that start within the next hour and have not yet received a reminder.
// The hourly scheduler covers every guild; this on-demand trigger is scoped to one.
func runEventRemindersHandler(guildRepo repositories.GuildRepository, eventRepo repositories.EventRepository, memberRepo repositories.MemberRepository, botClient *discord.BotClient) echo.HandlerFunc {
	return func(c echo.Context) error {
		var in runAnniversaryPayload
		if err := c.Bind(&in); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "invalid request body"})
		}
		in.GuildID = strings.TrimSpace(in.GuildID)

		if _, _, resp := authorizeGuild(c, guildRepo, memberRepo, in.GuildID, tierModerator); resp != nil {
			return resp
		}

		ctx := c.Request().Context()
		now := time.Now().UTC()
		cutoff := now.Add(time.Hour)

		upcoming, err := eventRepo.FindUpcomingForReminders(ctx, now, cutoff)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]interface{}{
				"ok":    false,
				"error": "failed to query events",
			})
		}

		reminded := 0
		processed := 0
		failures := []string{}

		for _, event := range upcoming {
			if event.GuildID != in.GuildID {
				continue
			}
			processed++
			for _, discordID := range event.MaybeIDs {
				msg := fmt.Sprintf(
					"⏰ Reminder: The **%s** event starts <t:%d:R>! Don't forget to update your RSVP if your plans have changed.",
					event.Title, event.ScheduledAt.Unix(),
				)
				if err := botClient.SendDMToUser(ctx, discordID, msg); err == nil {
					reminded++
				} else {
					failures = append(failures, discordID)
				}
			}
			if err := eventRepo.MarkReminderSent(ctx, event.ID, now); err != nil {
				failures = append(failures, "mark:"+event.ID)
			}
		}

		return c.JSON(http.StatusOK, map[string]interface{}{
			"ok":        true,
			"processed": processed,
			"reminded":  reminded,
			"failed":    failures,
		})
	}
}
