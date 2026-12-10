package discord

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/P-wig/GuildLogger2/backend/app/repositories"
)

// Preconditions RunAnniversaries reports instead of sending. Each transport maps them to
// its own surface (HTTP status or ephemeral reply). Messages double as the API's skip reasons.
var (
	ErrMilestonesDisabled    = errors.New("milestone notifications are disabled for this guild")
	ErrNoNotificationChannel = errors.New("no notification channel configured for this guild")
	ErrNoAnniversaryYears    = errors.New("no anniversary years configured")
	ErrAnniversaryAlreadyRan = errors.New("anniversary notifications already ran today")
)

// AnniversaryResult lists who was congratulated and whose message failed to send.
type AnniversaryResult struct {
	Notified []string
	Failed   []string
}

// NotificationService sends guild-wide notifications. Both the REST API and the /anniversary
// slash command call it, so the once-per-day guarantee holds regardless of who triggers a run.
type NotificationService struct {
	guildRepo  repositories.GuildRepository
	memberRepo repositories.MemberRepository
	bot        *BotClient
}

func NewNotificationService(guildRepo repositories.GuildRepository, memberRepo repositories.MemberRepository, bot *BotClient) *NotificationService {
	return &NotificationService{guildRepo: guildRepo, memberRepo: memberRepo, bot: bot}
}

// RunAnniversaries announces today's membership anniversaries in the guild's notification
// channel. Each guild is limited to one run per UTC day: the day is claimed atomically before
// anything is sent, so concurrent or repeated triggers cannot duplicate the announcements.
// A run that delivers nothing releases its claim so it can be retried.
func (s *NotificationService) RunAnniversaries(ctx context.Context, guild *repositories.Guild) (*AnniversaryResult, error) {
	cfg := guild.NotificationConfig.MilestoneNotifications
	if !cfg.Enabled {
		return nil, ErrMilestonesDisabled
	}
	if cfg.NotificationChannelID == "" {
		return nil, ErrNoNotificationChannel
	}
	if len(cfg.AnniversaryYears) == 0 {
		return nil, ErrNoAnniversaryYears
	}

	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	claimed, err := s.guildRepo.ClaimAnniversaryRun(ctx, guild.GuildID, day)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, ErrAnniversaryAlreadyRan
	}
	// The request context may already be cancelled when we need to undo the claim.
	release := func() {
		_ = s.guildRepo.ReleaseAnniversaryRun(context.WithoutCancel(ctx), guild.GuildID, day)
	}

	members, err := s.memberRepo.FindAnniversaryMembers(ctx, guild.GuildID, cfg.AnniversaryYears)
	if err != nil {
		release()
		return nil, err
	}

	result := &AnniversaryResult{Notified: make([]string, 0, len(members)), Failed: []string{}}
	for _, m := range members {
		years := now.Year() - m.DiscordJoinedAt.UTC().Year()
		msg := fmt.Sprintf("Happy %d-year anniversary <@%s>! Thank you for being a member of the server.", years, m.DiscordID)
		if err := s.bot.SendChannelMessage(ctx, cfg.NotificationChannelID, msg); err != nil {
			result.Failed = append(result.Failed, m.DiscordID)
			continue
		}
		result.Notified = append(result.Notified, m.DiscordID)
	}

	if len(result.Notified) == 0 && len(result.Failed) > 0 {
		release()
	}
	return result, nil
}
