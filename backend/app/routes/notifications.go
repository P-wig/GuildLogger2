package routes

import (
	"errors"
	"net/http"
	"strings"

	"github.com/P-wig/GuildLogger2/backend/app/discord"
	"github.com/P-wig/GuildLogger2/backend/app/repositories"
	"github.com/labstack/echo/v4"
)

type runAnniversaryPayload struct {
	GuildID string `json:"guildId"`
}

// RegisterNotificationsProtected registers all notification job routes on the JWT-guarded group.
func RegisterNotificationsProtected(g *echo.Group, guildRepo repositories.GuildRepository, memberRepo repositories.MemberRepository, notifications *discord.NotificationService, reminders *discord.ReminderService) {
	g.POST("/notifications/members/anniversaries/run", runAnniversaryNotificationsHandler(guildRepo, memberRepo, notifications))
	g.POST("/notifications/events/reminders/run", runEventRemindersHandler(guildRepo, memberRepo, reminders))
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

// runEventRemindersHandler runs the reminder pass now for the caller's guild. The background
// poller covers every guild; this on-demand trigger shares its claim logic, so it cannot double-send.
func runEventRemindersHandler(guildRepo repositories.GuildRepository, memberRepo repositories.MemberRepository, reminders *discord.ReminderService) echo.HandlerFunc {
	return func(c echo.Context) error {
		var in runAnniversaryPayload
		if err := c.Bind(&in); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "invalid request body"})
		}
		in.GuildID = strings.TrimSpace(in.GuildID)

		if _, _, resp := authorizeGuild(c, guildRepo, memberRepo, in.GuildID, tierModerator); resp != nil {
			return resp
		}

		res, err := reminders.RunDue(c.Request().Context(), in.GuildID)
		if err != nil {
			c.Logger().Errorf("reminder run %s: %v", in.GuildID, err)
			return c.JSON(http.StatusInternalServerError, map[string]interface{}{"ok": false, "error": "failed to run event reminders"})
		}

		return c.JSON(http.StatusOK, map[string]interface{}{
			"ok":        true,
			"processed": res.Events,
			"reminded":  res.Reminded,
			"failed":    res.Failed,
		})
	}
}
