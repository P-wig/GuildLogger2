package routes

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/P-wig/GuildLogger2/backend/app/repositories"
)

const (
	maxAnniversaryYear  = 50
	maxAnniversaryYears = 20
)

var discordIDPattern = regexp.MustCompile(`^\d{17,20}$`)

type notificationConfigPayload struct {
	Enabled               bool   `json:"enabled"`
	NotificationChannelID string `json:"notificationChannelId"`
	AnniversaryYears      []int  `json:"anniversaryYears"`
}

// validateMilestoneInput normalises the owner-editable milestone settings. Enabling requires a
// channel and at least one year, because the scheduled job would otherwise skip the guild silently.
func validateMilestoneInput(in notificationConfigPayload) (channelID string, years []int, err error) {
	channelID = strings.TrimSpace(in.NotificationChannelID)
	if channelID != "" && !discordIDPattern.MatchString(channelID) {
		return "", nil, errors.New("notificationChannelId must be a Discord channel ID")
	}

	seen := make(map[int]struct{}, len(in.AnniversaryYears))
	years = make([]int, 0, len(in.AnniversaryYears))
	for _, y := range in.AnniversaryYears {
		if y < 1 || y > maxAnniversaryYear {
			return "", nil, fmt.Errorf("anniversary years must be between 1 and %d", maxAnniversaryYear)
		}
		if _, dup := seen[y]; dup {
			continue
		}
		seen[y] = struct{}{}
		years = append(years, y)
	}
	if len(years) > maxAnniversaryYears {
		return "", nil, fmt.Errorf("at most %d anniversary years are allowed", maxAnniversaryYears)
	}
	sort.Ints(years)

	if in.Enabled {
		if channelID == "" {
			return "", nil, errors.New("a notification channel is required to enable anniversary announcements")
		}
		if len(years) == 0 {
			return "", nil, errors.New("at least one anniversary year is required to enable anniversary announcements")
		}
	}
	return channelID, years, nil
}

// updateNotificationConfigHandler saves the guild's anniversary announcement settings. Owner only,
// like the other guild configuration endpoints.
func updateNotificationConfigHandler(guildRepo repositories.GuildRepository, memberRepo repositories.MemberRepository) echo.HandlerFunc {
	return func(c echo.Context) error {
		guildID := strings.TrimSpace(c.Param("guildId"))
		if _, _, resp := authorizeGuild(c, guildRepo, memberRepo, guildID, tierOwner); resp != nil {
			return resp
		}

		var in notificationConfigPayload
		if err := c.Bind(&in); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "invalid request body"})
		}
		channelID, years, err := validateMilestoneInput(in)
		if err != nil {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": err.Error()})
		}

		if err := guildRepo.UpdateMilestoneSettings(c.Request().Context(), guildID, in.Enabled, channelID, years); err != nil {
			if errors.Is(err, repositories.ErrGuildNotFound) {
				return c.JSON(http.StatusNotFound, map[string]interface{}{"ok": false, "error": "guild not found"})
			}
			c.Logger().Errorf("update notification config %s: %v", guildID, err)
			return c.JSON(http.StatusInternalServerError, map[string]interface{}{"ok": false, "error": "failed to save notification settings"})
		}
		return c.JSON(http.StatusOK, map[string]interface{}{"ok": true})
	}
}
