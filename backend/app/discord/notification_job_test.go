package discord

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P-wig/GuildLogger2/backend/app/repositories"
)

type jobTestLogger struct{}

func (jobTestLogger) Errorf(string, ...interface{}) {}
func (jobTestLogger) Warnf(string, ...interface{})  {}
func (jobTestLogger) Infof(string, ...interface{})  {}

type fakeAnniversaryGuilds struct {
	repositories.GuildRepository
	guilds   []repositories.Guild
	claimed  map[string]string
	released int
}

func (f *fakeAnniversaryGuilds) FindBotInstalled(context.Context) ([]repositories.Guild, error) {
	return f.guilds, nil
}

func (f *fakeAnniversaryGuilds) ClaimAnniversaryRun(_ context.Context, guildID, day string) (bool, error) {
	if f.claimed[guildID] == day {
		return false, nil
	}
	f.claimed[guildID] = day
	return true, nil
}

func (f *fakeAnniversaryGuilds) ReleaseAnniversaryRun(_ context.Context, guildID, _ string) error {
	delete(f.claimed, guildID)
	f.released++
	return nil
}

type fakeAnniversaryMembers struct {
	repositories.MemberRepository
}

func (fakeAnniversaryMembers) FindAnniversaryMembers(context.Context, string, []int) ([]repositories.Member, error) {
	return []repositories.Member{{DiscordID: "u1", DiscordJoinedAt: time.Now().AddDate(-1, 0, 0)}}, nil
}

func anniversaryGuild(id string, enabled bool) repositories.Guild {
	g := repositories.Guild{GuildID: id}
	g.NotificationConfig.MilestoneNotifications.Enabled = enabled
	g.NotificationConfig.MilestoneNotifications.NotificationChannelID = "chan"
	g.NotificationConfig.MilestoneNotifications.AnniversaryYears = []int{1}
	return g
}

func newAnniversaryService(t *testing.T, status int, guilds ...repositories.Guild) (*NotificationService, *fakeAnniversaryGuilds, *atomic.Int32) {
	t.Helper()
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		posts.Add(1)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	repo := &fakeAnniversaryGuilds{guilds: guilds, claimed: map[string]string{}}
	return NewNotificationService(repo, fakeAnniversaryMembers{}, NewBotClient("t", srv.URL)), repo, &posts
}

func TestAnniversaryJobAnnouncesOncePerDayAndSkipsDisabledGuilds(t *testing.T) {
	svc, _, posts := newAnniversaryService(t, http.StatusOK, anniversaryGuild("on", true), anniversaryGuild("off", false))
	job := svc.AnniversaryJob(jobTestLogger{})

	for i := 0; i < 3; i++ {
		if err := job.Run(context.Background()); err != nil {
			t.Fatalf("pass %d: %v", i, err)
		}
	}
	if posts.Load() != 1 {
		t.Fatalf("messages posted = %d, want 1", posts.Load())
	}
}

func TestAnniversaryJobReleasesClaimAndReportsWhenDeliveryFails(t *testing.T) {
	svc, repo, _ := newAnniversaryService(t, http.StatusInternalServerError, anniversaryGuild("g1", true))
	if err := svc.AnniversaryJob(jobTestLogger{}).Run(context.Background()); err != nil {
		t.Fatalf("a failed send is reported in the result, not as a job error: %v", err)
	}
	if repo.released != 1 {
		t.Fatalf("claim released %d times, want 1 so the next pass retries", repo.released)
	}
}
