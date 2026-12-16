package routes

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/P-wig/GuildLogger2/backend/app/repositories"
	"github.com/P-wig/GuildLogger2/backend/app/session"
)

func TestValidateMilestoneInput(t *testing.T) {
	const ch = "123456789012345678"
	cases := []struct {
		name      string
		in        notificationConfigPayload
		wantYears []int
		wantErr   bool
	}{
		{"sorts and dedupes", notificationConfigPayload{Enabled: true, NotificationChannelID: ch, AnniversaryYears: []int{5, 1, 5, 2}}, []int{1, 2, 5}, false},
		{"disabled needs nothing", notificationConfigPayload{}, []int{}, false},
		{"enabled without channel", notificationConfigPayload{Enabled: true, AnniversaryYears: []int{1}}, nil, true},
		{"enabled without years", notificationConfigPayload{Enabled: true, NotificationChannelID: ch}, nil, true},
		{"channel is not an id", notificationConfigPayload{NotificationChannelID: "general"}, nil, true},
		{"year zero", notificationConfigPayload{AnniversaryYears: []int{0}}, nil, true},
		{"year too large", notificationConfigPayload{AnniversaryYears: []int{51}}, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, years, err := validateMilestoneInput(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && len(years) != len(tc.wantYears) {
				t.Fatalf("years = %v, want %v", years, tc.wantYears)
			}
			for i := range tc.wantYears {
				if err == nil && years[i] != tc.wantYears[i] {
					t.Fatalf("years = %v, want %v", years, tc.wantYears)
				}
			}
		})
	}

	t.Run("too many years", func(t *testing.T) {
		many := make([]int, 0, maxAnniversaryYears+1)
		for i := 1; i <= maxAnniversaryYears+1; i++ {
			many = append(many, i)
		}
		if _, _, err := validateMilestoneInput(notificationConfigPayload{AnniversaryYears: many}); err == nil {
			t.Fatal("expected error")
		}
	})
}

type fakeConfigGuilds struct {
	repositories.GuildRepository
	guild *repositories.Guild
	saved *notificationConfigPayload
}

func (f *fakeConfigGuilds) FindByGuildID(context.Context, string) (*repositories.Guild, error) {
	return f.guild, nil
}

func (f *fakeConfigGuilds) UpdateMilestoneSettings(_ context.Context, _ string, enabled bool, channelID string, years []int) error {
	f.saved = &notificationConfigPayload{Enabled: enabled, NotificationChannelID: channelID, AnniversaryYears: years}
	return nil
}

type noMembers struct{ repositories.MemberRepository }

func (noMembers) FindByGuildAndDiscordID(context.Context, string, string) (*repositories.Member, error) {
	return nil, nil
}

func putNotificationConfig(t *testing.T, repo *fakeConfigGuilds, discordID, body string) *httptest.ResponseRecorder {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("guildId")
	c.SetParamValues("g1")
	c.Set("user", &session.Claims{DiscordID: discordID})
	if err := updateNotificationConfigHandler(repo, noMembers{})(c); err != nil && !errors.Is(err, ErrResponseWritten) {
		t.Fatal(err)
	}
	return rec
}

func TestUpdateNotificationConfigIsOwnerOnly(t *testing.T) {
	const body = `{"enabled":true,"notificationChannelId":"123456789012345678","anniversaryYears":[2,1]}`
	repo := &fakeConfigGuilds{guild: &repositories.Guild{GuildID: "g1", OwnerDiscordID: "owner"}}

	if rec := putNotificationConfig(t, repo, "stranger", body); rec.Code != http.StatusForbidden || repo.saved != nil {
		t.Fatalf("non-owner: status = %d saved = %v", rec.Code, repo.saved)
	}

	rec := putNotificationConfig(t, repo, "owner", body)
	if rec.Code != http.StatusOK || repo.saved == nil || !repo.saved.Enabled || len(repo.saved.AnniversaryYears) != 2 || repo.saved.AnniversaryYears[0] != 1 {
		t.Fatalf("owner: status = %d saved = %+v", rec.Code, repo.saved)
	}
}

func TestUpdateNotificationConfigRejectsInvalidInput(t *testing.T) {
	repo := &fakeConfigGuilds{guild: &repositories.Guild{GuildID: "g1", OwnerDiscordID: "owner"}}
	rec := putNotificationConfig(t, repo, "owner", `{"enabled":true,"anniversaryYears":[1]}`)
	if rec.Code != http.StatusBadRequest || repo.saved != nil {
		t.Fatalf("status = %d saved = %v", rec.Code, repo.saved)
	}
}
