package discord

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/P-wig/GuildLogger2/backend/app/repositories"
)

// fakeReminderEvents embeds the interface so only the reminder methods need implementing.
type fakeReminderEvents struct {
	repositories.EventRepository
	queue     []*repositories.Event
	guildSeen string
	delivered []string
	sent      []string
}

func (f *fakeReminderEvents) ClaimDueReminder(_ context.Context, guildID string, _ time.Time, _, _ time.Duration, _ int) (*repositories.Event, error) {
	f.guildSeen = guildID
	if len(f.queue) == 0 {
		return nil, nil
	}
	e := f.queue[0]
	f.queue = f.queue[1:]
	return e, nil
}

func (f *fakeReminderEvents) MarkReminderDelivered(_ context.Context, _, discordID string) error {
	f.delivered = append(f.delivered, discordID)
	return nil
}

func (f *fakeReminderEvents) MarkReminderSent(_ context.Context, eventID string, _ time.Time) error {
	f.sent = append(f.sent, eventID)
	return nil
}

type fakeDM struct {
	fail map[string]bool
	sent []string
}

func (d *fakeDM) SendDMToUser(_ context.Context, id, _ string) error {
	if d.fail[id] {
		return errors.New("dm closed")
	}
	d.sent = append(d.sent, id)
	return nil
}

func newReminderEvent(attempts int, maybe, reminded []string) *repositories.Event {
	return &repositories.Event{
		ID: "e1", Title: "Raid", ScheduledAt: time.Now().Add(time.Hour),
		MaybeIDs: maybe, RemindedIDs: reminded, ReminderAttempts: attempts,
	}
}

func TestRunDueResumesWithoutReDMing(t *testing.T) {
	events := &fakeReminderEvents{queue: []*repositories.Event{newReminderEvent(2, []string{"a", "b", "c"}, []string{"a", "b"})}}
	dm := &fakeDM{}
	res, err := (&ReminderService{events: events, dm: dm}).RunDue(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(dm.sent) != 1 || dm.sent[0] != "c" {
		t.Fatalf("DMs sent = %v, want only [c]", dm.sent)
	}
	if res.Reminded != 1 || len(events.delivered) != 1 || len(events.sent) != 1 {
		t.Fatalf("res=%+v delivered=%v sent=%v", res, events.delivered, events.sent)
	}
}

func TestRunDueRetriesFailuresUntilAttemptCap(t *testing.T) {
	cases := []struct {
		name     string
		attempts int
		wantSent bool
	}{
		{"first failure stays open for retry", 1, false},
		{"last attempt gives up", reminderMaxAttempts, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := &fakeReminderEvents{queue: []*repositories.Event{newReminderEvent(tc.attempts, []string{"ok", "bad"}, nil)}}
			dm := &fakeDM{fail: map[string]bool{"bad": true}}
			res, err := (&ReminderService{events: events, dm: dm}).RunDue(context.Background(), "")
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Failed) != 1 || res.Failed[0] != "bad" {
				t.Fatalf("Failed = %v", res.Failed)
			}
			if got := len(events.sent) == 1; got != tc.wantSent {
				t.Fatalf("marked sent = %v, want %v", got, tc.wantSent)
			}
		})
	}
}

func TestRunDuePassesGuildScope(t *testing.T) {
	events := &fakeReminderEvents{}
	if _, err := (&ReminderService{events: events, dm: &fakeDM{}}).RunDue(context.Background(), "g1"); err != nil {
		t.Fatal(err)
	}
	if events.guildSeen != "g1" {
		t.Fatalf("guild = %q", events.guildSeen)
	}
}

func TestRunDueStopsWhenContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	events := &fakeReminderEvents{queue: []*repositories.Event{newReminderEvent(1, []string{"a"}, nil)}}
	if _, err := (&ReminderService{events: events, dm: &fakeDM{}}).RunDue(ctx, ""); err == nil {
		t.Fatal("expected context error")
	}
	if len(events.sent) != 0 {
		t.Fatal("cancelled run must not mark the event sent")
	}
}
