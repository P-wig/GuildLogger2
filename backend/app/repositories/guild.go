package repositories

import (
	"context"
	"errors"
	"time"
)

var ErrGuildAlreadyExists = errors.New("guild already connected")
var ErrGuildNotFound = errors.New("guild not found")

type GuildRoleType string

const (
	GuildRoleTypeDefault GuildRoleType = "default"
	GuildRoleTypeRanked  GuildRoleType = "ranked"
)

// GuildRole mirrors a Discord role and stores app-specific metadata.
// Position should mirror Discord role position (higher number = higher role).
type GuildRole struct {
	DiscordRoleID  string        `bson:"discordRoleId"  json:"discordRoleId"`
	Name           string        `bson:"name"           json:"name"`
	Position       int           `bson:"position"       json:"position"`
	Type           GuildRoleType `bson:"type"           json:"type"`
	AppPermissions []string      `bson:"appPermissions" json:"appPermissions"`
	Managed        bool          `bson:"managed"        json:"managed"`
	IsDefault      bool          `bson:"isDefault"      json:"isDefault"`
}

// GuildStatusRoleConfig defines which role IDs represent active/inactive/moderator members.
type GuildStatusRoleConfig struct {
	ActiveRoleID     string   `bson:"activeRoleId"     json:"activeRoleId"`
	InactiveRoleID   string   `bson:"inactiveRoleId"   json:"inactiveRoleId"`
	ModeratorRoleIDs []string `bson:"moderatorRoleIds" json:"moderatorRoleIds"`
}

// Milestones are notification-only.
type GuildMilestoneNotificationConfig struct {
	Enabled               bool   `bson:"enabled"               json:"enabled"`
	NotificationChannelID string `bson:"notificationChannelId" json:"notificationChannelId"`
	AnniversaryYears      []int  `bson:"anniversaryYears"      json:"anniversaryYears"`
	HostedEventCounts     []int  `bson:"hostedEventCounts"     json:"hostedEventCounts"`
	AttendedEventCounts   []int  `bson:"attendedEventCounts"   json:"attendedEventCounts"`
	// LastRunDay (UTC, YYYY-MM-DD) is the last day anniversary messages were sent, so
	// repeated triggers on the same day cannot re-announce the same milestones.
	LastRunDay string `bson:"lastRunDay,omitempty" json:"-"`
}

// GuildNotificationConfig stores guild-level communication settings.
type GuildNotificationConfig struct {
	StatusRoles            GuildStatusRoleConfig            `bson:"statusRoles"            json:"statusRoles"`
	MilestoneNotifications GuildMilestoneNotificationConfig `bson:"milestoneNotifications" json:"milestoneNotifications"`
}

// GuildEventTypeConfig pairs an event type name with the Discord channel where events of that type are announced.
type GuildEventTypeConfig struct {
	Name         string `bson:"name"         json:"name"`
	ChannelID    string `bson:"channelId"    json:"channelId"`
	IsQuickEvent bool   `bson:"isQuickEvent" json:"isQuickEvent"`
}

// GuildEventConfig defines the per-event-type channel mapping and event-type list used by bot slash commands.
type GuildEventConfig struct {
	EventTypes []GuildEventTypeConfig `bson:"eventTypes"      json:"eventTypes"`
	// VoiceCategoryID is the Discord category under which event voice channels are created.
	VoiceCategoryID string `bson:"voiceCategoryId" json:"voiceCategoryId"`
	// LobbyChannelID is the voice channel members are moved back to after an event ends.
	LobbyChannelID string `bson:"lobbyChannelId"  json:"lobbyChannelId"`
	// LogsChannelID is the Discord channel where a copy of every submitted event log is posted.
	LogsChannelID string `bson:"logsChannelId"   json:"logsChannelId"`
	// CommandChannelID is the only Discord text channel from which slash commands are accepted.
	// Leave empty to allow commands from any channel.
	CommandChannelID string `bson:"commandChannelId" json:"commandChannelId"`
}

// Guild is the aggregate root for guild configuration and role hierarchy.
type Guild struct {
	ID                 string                  `bson:"_id,omitempty"            json:"-"`
	GuildID            string                  `bson:"guildId"                  json:"guildId"`
	Name               string                  `bson:"name"                     json:"name"`
	OwnerDiscordID     string                  `bson:"ownerDiscordId"           json:"ownerDiscordId"`
	Roles              []GuildRole             `bson:"roles"                    json:"roles"`
	NotificationConfig GuildNotificationConfig `bson:"notificationConfig"       json:"notificationConfig"`
	EventConfig        GuildEventConfig        `bson:"eventConfig"              json:"eventConfig"`
	BotInstalled       bool                    `bson:"botInstalled"             json:"botInstalled"`
	BotInstalledAt     *time.Time              `bson:"botInstalledAt,omitempty" json:"botInstalledAt,omitempty"`
	CreatedAt          time.Time               `bson:"createdAt"                json:"createdAt"`
	UpdatedAt          time.Time               `bson:"updatedAt"                json:"updatedAt"`
}

type GuildRepository interface {
	// Base CRUD
	Create(ctx context.Context, guild *Guild) error
	FindByGuildID(ctx context.Context, guildID string) (*Guild, error)
	FindByOwnerDiscordID(ctx context.Context, ownerDiscordID string) ([]Guild, error)
	FindByGuildIDs(ctx context.Context, guildIDs []string) ([]Guild, error)
	// FindBotInstalled returns every guild the bot has been verified in.
	FindBotInstalled(ctx context.Context) ([]Guild, error)
	Update(ctx context.Context, guildID string, guild *Guild) error
	Delete(ctx context.Context, guildID string) error

	// Bot installation
	SetBotInstalled(ctx context.Context, guildID string) error
	SetBotInstalledWithRoles(ctx context.Context, guildID string, roles []GuildRole) error

	// Role operations
	UpsertRole(ctx context.Context, guildID string, role GuildRole) error

	// Guild-level configuration
	UpdateStatusRoleConfig(ctx context.Context, guildID string, cfg GuildStatusRoleConfig) error
	UpdateConfigAndRoles(ctx context.Context, guildID string, cfg GuildStatusRoleConfig, roles []GuildRole) error
	// UpdateEventConfig saves the guild's events channel ID and event type list.
	UpdateEventConfig(ctx context.Context, guildID string, cfg GuildEventConfig) error
	// UpdateMilestoneSettings sets only the owner-editable milestone fields, so lastRunDay and the
	// other counters in the same config survive.
	UpdateMilestoneSettings(ctx context.Context, guildID string, enabled bool, channelID string, years []int) error

	// ClaimAnniversaryRun atomically records day as the guild's last anniversary run.
	// Returns false when that day was already recorded.
	ClaimAnniversaryRun(ctx context.Context, guildID, day string) (bool, error)
	// ReleaseAnniversaryRun clears a claim made for day so a run that delivered nothing can be retried.
	ReleaseAnniversaryRun(ctx context.Context, guildID, day string) error

	EnsureIndexes(ctx context.Context) error
}
