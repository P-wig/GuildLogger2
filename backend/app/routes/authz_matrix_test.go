package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/P-wig/GuildLogger2/backend/app/discord"
	"github.com/P-wig/GuildLogger2/backend/app/repositories"
	"github.com/P-wig/GuildLogger2/backend/app/session"
)

// fakeEventLookup serves one event. Any other repository call panics, which fails the test: a
// denied caller must never reach a write or a second read.
type fakeEventLookup struct{ repositories.EventRepository }

func (fakeEventLookup) FindByID(_ context.Context, id string) (*repositories.Event, error) {
	return &repositories.Event{ID: id, GuildID: "g1", HostDiscordID: "owner", Status: repositories.EventStatusOpen}, nil
}

// TestStrangerIsDeniedOnEveryGuildScopedRoute drives the real routes as a signed-in user who is not
// a member of the guild. It guards the class of bug where a handler kept running after the
// authorization helper had already sent a 403.
func TestStrangerIsDeniedOnEveryGuildScopedRoute(t *testing.T) {
	guilds := &fakeConfigGuilds{guild: &repositories.Guild{GuildID: "g1", OwnerDiscordID: "owner"}}
	members := noMembers{}
	events := fakeEventLookup{}

	e := echo.New()
	e.HTTPErrorHandler = HTTPErrorHandler(e)
	g := e.Group("/api", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			c.Set("user", &session.Claims{DiscordID: "stranger"})
			return next(c)
		}
	})
	RegisterEventsProtected(g, events, nil, guilds, members, nil, nil)
	RegisterGuildsProtected(g, guilds, members, events, nil, nil, nil, nil, nil, nil)
	RegisterMembersProtected(g, guilds, members, nil)
	RegisterNotificationsProtected(g, guilds, members, discord.NewNotificationService(guilds, members, nil), discord.NewReminderService(events, nil))

	routes := []struct{ method, path string }{
		{"POST", "/api/events"},
		{"GET", "/api/events?guildId=g1"},
		{"GET", "/api/events/ev1"},
		{"POST", "/api/events/ev1/register"},
		{"POST", "/api/events/ev1/unregister"},
		{"POST", "/api/events/ev1/maybe"},
		{"POST", "/api/events/ev1/unmaybe"},
		{"POST", "/api/events/ev1/decline"},
		{"POST", "/api/events/ev1/undecline"},
		{"POST", "/api/events/ev1/mod-mail"},
		{"POST", "/api/events/ev1/start"},
		{"POST", "/api/events/ev1/end"},
		{"POST", "/api/events/ev1/close-channel"},
		{"POST", "/api/events/ev1/abort"},
		{"GET", "/api/event-reports?guildId=g1"},
		{"GET", "/api/guilds/g1/dashboard"},
		{"POST", "/api/guilds/g1/members/merge"},
		{"PUT", "/api/guilds/g1/config/notifications"},
		{"GET", "/api/guilds/g1/members/sync-status"},
		{"POST", "/api/guilds/g1/members/sync"},
		{"DELETE", "/api/guilds/g1"},
		{"GET", "/api/guilds/g1/event-logs"},
		{"POST", "/api/guilds/g1/event-logs"},
		{"PUT", "/api/guilds/g1/event-logs/l1"},
		{"DELETE", "/api/guilds/g1/event-logs/l1"},
		{"GET", "/api/guilds/g1/active-events"},
		{"DELETE", "/api/guilds/g1/active-events/ev1"},
		{"GET", "/api/members/u1/stats?guildId=g1"},
		{"POST", "/api/notifications/members/anniversaries/run"},
		{"POST", "/api/notifications/events/reminders/run"},
	}

	for _, r := range routes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			body := strings.NewReader(`{"guildId":"g1"}`)
			req := httptest.NewRequest(r.method, r.path, body)
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			rec := httptest.NewRecorder()

			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Fatalf("handler ran past the authorization check and panicked: %v", p)
					}
				}()
				e.ServeHTTP(rec, req)
			}()

			if rec.Code < 400 || rec.Code >= 500 {
				t.Fatalf("status = %d, want a 4xx denial; body: %s", rec.Code, rec.Body.String())
			}
			dec := json.NewDecoder(rec.Body)
			var first map[string]interface{}
			if err := dec.Decode(&first); err != nil {
				t.Fatalf("body is not JSON: %v", err)
			}
			if first["ok"] != false {
				t.Fatalf("denial body = %v", first)
			}
			if err := dec.Decode(&struct{}{}); err != io.EOF {
				t.Fatalf("a second JSON document followed the denial (handler kept running): %v", err)
			}
		})
	}

	if guilds.saved != nil {
		t.Fatal(fmt.Sprintf("a denied request modified guild settings: %+v", guilds.saved))
	}
	_ = http.StatusOK
}
