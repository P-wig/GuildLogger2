package repositories

import (
	"context"
	"errors"
	"time"
)

var ErrEventNotFound = errors.New("event not found")
var ErrAlreadyRegistered = errors.New("already registered for this event")
var ErrNotRegistered = errors.New("not registered for this event")
var ErrRegistrationClosed = errors.New("registration is closed for this event")
var ErrEventAtCapacity = errors.New("event is at capacity")
var ErrInvalidStatusTransition = errors.New("invalid event status transition")
var ErrReportNotFound = errors.New("event report not found")
var ErrAlreadyMaybe = errors.New("already marked as maybe for this event")
var ErrNotMaybe = errors.New("not in maybe list for this event")
var ErrAlreadyDeclined = errors.New("already declined this event")
var ErrNotDeclined = errors.New("not declined for this event")

type EventStatus string

const (
	EventStatusOpen   EventStatus = "open"
	EventStatusActive EventStatus = "active"
	EventStatusClosed EventStatus = "closed"
)

// EventReport is a permanent record submitted by the host when closing an event.
// Stored in its own collection and outlives the source event document.
type EventReport struct {
	ID            string `bson:"_id,omitempty" json:"id"`
	EventID       string `bson:"eventId,omitempty" json:"eventId,omitempty"`
	GuildID       string `bson:"guildId" json:"guildId"`
	HostDiscordID string `bson:"hostDiscordId" json:"hostDiscordId"`
	// EventType is copied from the source event so the report keeps its identity after the
	// event document is deleted. Empty for older reports and untyped manual logs.
	EventType            string    `bson:"eventType,omitempty" json:"eventType,omitempty"`
	EventDate            time.Time `bson:"eventDate" json:"eventDate"`
	ParticipantIDs       []string  `bson:"participantIds" json:"participantIds"`
	Summary              string    `bson:"summary" json:"summary"`
	SubmittedAt          time.Time `bson:"submittedAt" json:"submittedAt"`
	SubmittedByDiscordID string    `bson:"submittedByDiscordId" json:"submittedByDiscordId"`
	LogsChannelID        string    `bson:"logsChannelId,omitempty" json:"logsChannelId,omitempty"`
	LogsMessageID        string    `bson:"logsMessageId,omitempty" json:"logsMessageId,omitempty"`
}

// MemberMergeResult summarizes the reports touched by reassigning one member to another.
type MemberMergeResult struct {
	HostedTransferred        int64 `json:"hostedTransferred"`
	ParticipationTransferred int64 `json:"participationTransferred"`
	DuplicatesResolved       int64 `json:"duplicatesResolved"`
}

// Event is the aggregate root for a scheduled guild event.
// Events may be deleted after closing; reports are the permanent record.
type Event struct {
	ID                    string      `bson:"_id,omitempty"                    json:"id"`
	GuildID               string      `bson:"guildId"                          json:"guildId"`
	HostDiscordID         string      `bson:"hostDiscordId"                    json:"hostDiscordId"`
	Title                 string      `bson:"title"                            json:"title"`
	EventType             string      `bson:"eventType"                        json:"eventType"`
	Description           string      `bson:"description"                      json:"description"`
	AttendingIDs          []string    `bson:"attendingIds"                     json:"attendingIds"`
	MaybeIDs              []string    `bson:"maybeIds"                         json:"maybeIds"`
	NotAttendingIDs       []string    `bson:"notAttendingIds"                  json:"notAttendingIds"`
	ScheduledAt           time.Time   `bson:"scheduledAt"                      json:"scheduledAt"`
	Status                EventStatus `bson:"status"                           json:"status"`
	ChannelID             string      `bson:"channelId"                        json:"channelId"`
	AnnouncementMessageID string      `bson:"announcementMessageId,omitempty"  json:"announcementMessageId,omitempty"`
	ReminderEnabled       bool        `bson:"reminderEnabled"                  json:"reminderEnabled"`
	Capacity              int         `bson:"capacity"                         json:"capacity"`
	VoiceChannelID        string      `bson:"voiceChannelId,omitempty"          json:"voiceChannelId,omitempty"`
	VoiceMemberIDs        []string    `bson:"voiceMemberIds,omitempty"          json:"voiceMemberIds,omitempty"`
	// LobbyMoveChannelID is the lobby channel on which the bot granted the host Move Members for
	// this event. Non-empty means that grant is still outstanding and must be revoked.
	LobbyMoveChannelID string     `bson:"lobbyMoveChannelId,omitempty"     json:"-"`
	CutoffAt           *time.Time `bson:"cutoffAt,omitempty"               json:"cutoffAt,omitempty"`
	ReminderSentAt     *time.Time `bson:"reminderSentAt,omitempty"         json:"reminderSentAt,omitempty"`
	// RemindedIDs, ReminderAttempts and ReminderLeaseUntil let an interrupted reminder run resume
	// without re-DMing anyone and bound how often a failing run is retried.
	RemindedIDs        []string   `bson:"remindedIds,omitempty"            json:"-"`
	ReminderAttempts   int        `bson:"reminderAttempts"                 json:"-"`
	ReminderLeaseUntil *time.Time `bson:"reminderLeaseUntil,omitempty"     json:"-"`
	ModMailSentAt      *time.Time `bson:"modMailSentAt,omitempty"          json:"modMailSentAt,omitempty"`
	ModMailCount       int        `bson:"modMailCount"                     json:"modMailCount"`
	StartedAt          *time.Time `bson:"startedAt,omitempty"              json:"startedAt,omitempty"`
	ClosedAt           *time.Time `bson:"closedAt,omitempty"               json:"closedAt,omitempty"`
	CreatedAt          time.Time  `bson:"createdAt"                        json:"createdAt"`
	UpdatedAt          time.Time  `bson:"updatedAt"                        json:"updatedAt"`
}

// EventRepository defines the contract for event data access operations.
type EventRepository interface {
	Create(ctx context.Context, event *Event) error

	// FindByID retrieves an event by its ID string.
	// Returns (nil, nil) if not found; only returns error on DB failure.
	FindByID(ctx context.Context, eventID string) (*Event, error)

	FindByGuildID(ctx context.Context, guildID string) ([]Event, error)

	// Update replaces the event document. Returns ErrEventNotFound if missing.
	Update(ctx context.Context, eventID string, event *Event) error

	Delete(ctx context.Context, eventID string) error

	// AddAttendee registers a member for the event.
	// Returns ErrAlreadyRegistered if already attending, ErrEventNotFound if event missing.
	AddAttendee(ctx context.Context, eventID, discordID string) error

	// RemoveAttendee unregisters a member from the event.
	// Returns ErrNotRegistered if not attending, ErrEventNotFound if event missing.
	RemoveAttendee(ctx context.Context, eventID, discordID string) error

	// AddMaybe marks a member as "maybe" attending (Skirmish events).
	// Automatically removes the member from attendingIds and notAttendingIds.
	// Returns ErrAlreadyMaybe if already maybe, ErrEventNotFound if event missing.
	AddMaybe(ctx context.Context, eventID, discordID string) error

	// RemoveMaybe removes a member's "maybe" response.
	// Returns ErrNotMaybe if not in the maybe list.
	RemoveMaybe(ctx context.Context, eventID, discordID string) error

	// AddDecline marks a member as "not attending".
	// Automatically removes the member from attendingIds and maybeIds.
	// Returns ErrAlreadyDeclined if already declined.
	AddDecline(ctx context.Context, eventID, discordID string) error

	// RemoveDecline removes a member's "not attending" response.
	// Returns ErrNotDeclined if not in the declined list.
	RemoveDecline(ctx context.Context, eventID, discordID string) error

	// Start transitions the event from open → active and records StartedAt.
	// Returns ErrInvalidStatusTransition if not currently open.
	Start(ctx context.Context, eventID string) error

	// Close transitions the event from active → closed and records ClosedAt.
	// Returns ErrInvalidStatusTransition if not currently active.
	// The report is created separately via EventReportRepository.
	Close(ctx context.Context, eventID string) error

	// GetLiveEventCounts returns count of open/active events from the events collection.
	GetLiveEventCounts(ctx context.Context, guildID string) (openOrActiveCount int64, err error)

	// ClaimDueReminder atomically leases one event that starts within lead of now, has a maybe RSVP,
	// is not yet marked sent, has no live lease and has used fewer than maxAttempts. The returned
	// event carries the incremented attempt count. guildID is optional. Returns (nil, nil) when
	// nothing is due, so concurrent runners and crashed runs can never process an event twice at once.
	ClaimDueReminder(ctx context.Context, guildID string, now time.Time, lead, lease time.Duration, maxAttempts int) (*Event, error)

	// MarkReminderDelivered records that discordID was DM'd so a retry skips them.
	MarkReminderDelivered(ctx context.Context, eventID, discordID string) error

	// MarkReminderSent sets reminderSentAt, ending the event's reminder work.
	MarkReminderSent(ctx context.Context, eventID string, sentAt time.Time) error

	// SetLobbyMoveChannel records (or, with an empty channelID, clears) the lobby channel on which
	// the host holds a bot-granted Move Members overwrite. Targeted $set so it cannot clobber
	// concurrent RSVP writes the way a full Update would.
	SetLobbyMoveChannel(ctx context.Context, eventID, channelID string) error

	// TryRecordModMailSend atomically increments modMailCount when it is below limit and
	// stamps modMailSentAt. Returns false when the limit has already been reached, which
	// makes it safe against concurrent button presses.
	TryRecordModMailSend(ctx context.Context, eventID string, limit int, sentAt time.Time) (bool, error)

	EnsureIndexes(ctx context.Context) error
}

// EventReportRepository defines the contract for permanent event report storage.
type EventReportRepository interface {
	// Create inserts a new report. SubmittedAt is set by the implementation.
	Create(ctx context.Context, report *EventReport) error

	// FindByID retrieves a report by its log ID.
	// Returns (nil, nil) if not found.
	FindByID(ctx context.Context, logID string) (*EventReport, error)

	// FindByEventID retrieves the report for a specific event.
	// Returns (nil, nil) if not found.
	FindByEventID(ctx context.Context, eventID string) (*EventReport, error)

	// FindByGuildID retrieves all reports for a guild, ordered by EventDate descending.
	FindByGuildID(ctx context.Context, guildID string) ([]EventReport, error)

	// GetGuildClosedEventCount returns closed-event count from event_reports (source of truth).
	GetGuildClosedEventCount(ctx context.Context, guildID string) (int64, error)

	// GetGuildMemberActivity returns hosted/attended aggregates per member for leaderboard/table enrichment.
	GetGuildMemberActivity(ctx context.Context, guildID string) ([]GuildDashboardLeaderboardEntry, error)

	// FindDashboardEvents retrieves and filters event reports for dashboard display.
	// Returns rows containing event summaries and participant info, suitable for search/filter UI.
	FindDashboardEvents(ctx context.Context, guildID string, filter GuildDashboardEventFilter) ([]GuildDashboardEventRow, error)

	// Update replaces mutable fields (host, eventDate, participantIds, summary) for an existing report.
	// Returns ErrReportNotFound if no document matches logID.
	Update(ctx context.Context, logID string, report *EventReport) error

	// Delete removes a report by its ID.
	// Returns ErrReportNotFound if no document matches logID.
	Delete(ctx context.Context, logID string) error

	// SetLogMessageRef stores the Discord log channel/message IDs used for embed synchronization.
	SetLogMessageRef(ctx context.Context, logID, channelID, messageID string) error

	// ReassignMember rewrites every report reference in a guild from one Discord ID to
	// another, used when a member replaces their Discord account.
	ReassignMember(ctx context.Context, guildID, fromDiscordID, toDiscordID string) (*MemberMergeResult, error)

	EnsureIndexes(ctx context.Context) error
}
