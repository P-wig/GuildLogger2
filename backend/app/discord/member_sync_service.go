package discord

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/P-wig/GuildLogger2/backend/app/repositories"
)

var (
	// ErrActiveRoleNotConfigured means the owner has not chosen the role that marks guild members.
	ErrActiveRoleNotConfigured = errors.New("member role not configured")
	// ErrDiscordFetchFailed means the member list could not be obtained, or came back empty.
	ErrDiscordFetchFailed = errors.New("failed to fetch guild members from Discord")
)

// memberSyncTimeout bounds one guild's sync in the background loop so a slow guild cannot
// stall every guild queued behind it.
const memberSyncTimeout = time.Minute

// MemberSyncService mirrors a guild's Discord members into GuildLogger. Access tiers are
// derived from these mirrored roles, so how stale they are is how long a demoted moderator
// keeps their access. Running it on a schedule as well as on demand bounds that window.
type MemberSyncService struct {
	guildRepo  repositories.GuildRepository
	memberRepo repositories.MemberRepository
	bot        *BotClient
}

func NewMemberSyncService(guildRepo repositories.GuildRepository, memberRepo repositories.MemberRepository, bot *BotClient) *MemberSyncService {
	return &MemberSyncService{guildRepo: guildRepo, memberRepo: memberRepo, bot: bot}
}

// SyncGuild fetches the guild's members from Discord, upserts those holding the active role,
// and removes stored members who no longer qualify. It returns the number of members synced.
func (s *MemberSyncService) SyncGuild(ctx context.Context, guild *repositories.Guild) (int, error) {
	guildID := guild.GuildID
	activeRoleID := guild.NotificationConfig.StatusRoles.ActiveRoleID
	if activeRoleID == "" {
		return 0, ErrActiveRoleNotConfigured
	}
	inactiveRoleID := guild.NotificationConfig.StatusRoles.InactiveRoleID

	// Ranked roles are stored sorted by position descending (highest first) from UpsertRole.
	var rankedRoles []repositories.GuildRole
	for _, r := range guild.Roles {
		if r.Type == repositories.GuildRoleTypeRanked {
			rankedRoles = append(rankedRoles, r)
		}
	}

	discordMembers, err := s.bot.GetGuildMembers(ctx, guildID)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrDiscordFetchFailed, err)
	}
	// The bot is itself a member, so an empty list means the fetch is broken (for example a
	// missing members intent). Reconciling against it would wipe every stored member.
	if len(discordMembers) == 0 {
		return 0, fmt.Errorf("%w: Discord returned no members", ErrDiscordFetchFailed)
	}

	// Track every Discord ID that passes the filter and gets upserted.
	syncedIDs := make(map[string]struct{}, len(discordMembers))

	synced := 0
	for _, dm := range discordMembers {
		if dm.User == nil || dm.User.ID == "" {
			continue
		}

		memberRoleSet := make(map[string]struct{}, len(dm.Roles))
		for _, rid := range dm.Roles {
			memberRoleSet[rid] = struct{}{}
		}

		// The active role is the baseline — anyone without it is not a guild member.
		// Members who also hold the inactive role are considered retired.
		if _, hasActive := memberRoleSet[activeRoleID]; !hasActive {
			continue
		}

		memberStatus := repositories.MemberStatusActive
		if inactiveRoleID != "" {
			if _, hasInactive := memberRoleSet[inactiveRoleID]; hasInactive {
				memberStatus = repositories.MemberStatusInactive
			}
		}

		// Resolve highest-position ranked role the member holds.
		rankedRoleID := ""
		for _, rr := range rankedRoles {
			if _, has := memberRoleSet[rr.DiscordRoleID]; has {
				rankedRoleID = rr.DiscordRoleID
				break
			}
		}

		// Prefer server nick > global display name > username for display.
		displayName := dm.User.Username
		if dm.User.GlobalName != "" {
			displayName = dm.User.GlobalName
		}
		if dm.Nick != "" {
			displayName = dm.Nick
		}

		if err := s.memberRepo.Upsert(ctx, &repositories.Member{
			GuildID:         guildID,
			DiscordID:       dm.User.ID,
			Username:        displayName,
			AvatarHash:      dm.User.Avatar,
			RoleIDs:         dm.Roles,
			Status:          memberStatus,
			RankedRoleID:    rankedRoleID,
			DiscordJoinedAt: dm.JoinedAt,
		}); err != nil {
			return synced, fmt.Errorf("upsert member %s: %w", dm.User.ID, err)
		}

		syncedIDs[dm.User.ID] = struct{}{}
		synced++
	}

	// Reconcile: any stored member Discord did not return (or who no longer holds a
	// qualifying role) is no longer a guild member — remove them.
	storedMembers, err := s.memberRepo.FindByGuildID(ctx, guildID)
	if err != nil {
		return synced, err
	}
	for _, m := range storedMembers {
		if _, stillPresent := syncedIDs[m.DiscordID]; !stillPresent {
			if err := s.memberRepo.Delete(ctx, guildID, m.DiscordID); err != nil {
				return synced, fmt.Errorf("remove departed member %s: %w", m.DiscordID, err)
			}
		}
	}

	return synced, nil
}

// Start re-syncs every bot-installed guild on a fixed interval until ctx is cancelled.
func (s *MemberSyncService) Start(ctx context.Context, interval time.Duration, logger Logger) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.syncAll(ctx, logger)
			}
		}
	}()
}

func (s *MemberSyncService) syncAll(ctx context.Context, logger Logger) {
	// A panic here would take down the whole process, unlike one inside a request handler.
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("member sync: recovered from panic: %v", r)
		}
	}()

	guilds, err := s.guildRepo.FindBotInstalled(ctx)
	if err != nil {
		logger.Errorf("member sync: list guilds: %v", err)
		return
	}
	for i := range guilds {
		g := &guilds[i]
		if g.NotificationConfig.StatusRoles.ActiveRoleID == "" {
			continue
		}
		gctx, cancel := context.WithTimeout(ctx, memberSyncTimeout)
		_, err := s.SyncGuild(gctx, g)
		cancel()
		if err != nil {
			logger.Errorf("member sync: guild %s: %v", g.GuildID, err)
		}
	}
}
