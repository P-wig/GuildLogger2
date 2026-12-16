package discord

import (
	"context"
	"fmt"
	"time"

	"github.com/P-wig/GuildLogger2/backend/app/repositories"
)

const (
	reminderLead        = time.Hour
	reminderLease       = 2 * time.Minute
	reminderMaxAttempts = 3

	// ReminderPollInterval bounds how late a reminder can be after its T-1h mark.
	ReminderPollInterval = time.Minute
)

type dmSender interface {
	SendDMToUser(ctx context.Context, userDiscordID, content string) error
}

// ReminderResult summarises one RunDue pass.
type ReminderResult struct {
	Events   int
	Reminded int
	Failed   []string
}

// ReminderService DMs "maybe" attendees one hour before an event. All progress lives in Mongo
// (lease, attempt count, remindedIds), so a restart or a second instance resumes where the last
// run stopped and no attendee is DM'd twice.
type ReminderService struct {
	events repositories.EventRepository
	dm     dmSender
}

func NewReminderService(events repositories.EventRepository, bot *BotClient) *ReminderService {
	return &ReminderService{events: events, dm: bot}
}

// RunDue sends reminders for every event inside its T-1h window, optionally limited to one guild.
// A failed DM is retried on a later pass until reminderMaxAttempts, then given up on.
func (s *ReminderService) RunDue(ctx context.Context, guildID string) (*ReminderResult, error) {
	res := &ReminderResult{Failed: []string{}}
	for {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		event, err := s.events.ClaimDueReminder(ctx, guildID, time.Now().UTC(), reminderLead, reminderLease, reminderMaxAttempts)
		if err != nil {
			return res, err
		}
		if event == nil {
			return res, nil
		}
		res.Events++
		if err := s.deliver(ctx, event, res); err != nil {
			return res, err
		}
	}
}

func (s *ReminderService) deliver(ctx context.Context, event *repositories.Event, res *ReminderResult) error {
	already := make(map[string]struct{}, len(event.RemindedIDs))
	for _, id := range event.RemindedIDs {
		already[id] = struct{}{}
	}
	msg := fmt.Sprintf(
		"⏰ Reminder: The **%s** event starts <t:%d:R>! Don't forget to update your RSVP if your plans have changed.",
		event.Title, event.ScheduledAt.Unix(),
	)

	failed := 0
	for _, id := range event.MaybeIDs {
		if _, ok := already[id]; ok {
			continue
		}
		if err := s.dm.SendDMToUser(ctx, id, msg); err != nil {
			failed++
			res.Failed = append(res.Failed, id)
			continue
		}
		res.Reminded++
		if err := s.events.MarkReminderDelivered(ctx, event.ID, id); err != nil {
			return err
		}
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Otherwise the lease expires and a later pass retries only the failed recipients.
	if failed == 0 || event.ReminderAttempts >= reminderMaxAttempts {
		return s.events.MarkReminderSent(ctx, event.ID, time.Now().UTC())
	}
	return nil
}

// Start runs RunDue immediately, so a restart catches up, and then on every interval until ctx ends.
func (s *ReminderService) Start(ctx context.Context, interval time.Duration, logger Logger) {
	go func() {
		s.runLogged(ctx, logger)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runLogged(ctx, logger)
			}
		}
	}()
}

func (s *ReminderService) runLogged(ctx context.Context, logger Logger) {
	// A panic here would take down the whole process, unlike one inside a request handler.
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("reminders: recovered from panic: %v", r)
		}
	}()
	res, err := s.RunDue(ctx, "")
	if err != nil && ctx.Err() == nil {
		logger.Errorf("reminders: %v", err)
	}
	if res.Events > 0 {
		logger.Infof("reminders: processed %d event(s), sent %d DM(s), %d failed", res.Events, res.Reminded, len(res.Failed))
	}
}
