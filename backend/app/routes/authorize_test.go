package routes

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/P-wig/GuildLogger2/backend/app/repositories"
	"github.com/P-wig/GuildLogger2/backend/app/session"
)

// A denial must return a non-nil error: c.JSON returns nil on success, so a helper that returned
// it directly let every handler carry on after sending a 401/403/404.
func TestAuthorizeGuildDenialStopsTheHandler(t *testing.T) {
	guild := &repositories.Guild{GuildID: "g1", OwnerDiscordID: "owner"}
	cases := []struct {
		name     string
		guild    *repositories.Guild
		user     *session.Claims
		guildID  string
		tier     memberTier
		wantCode int
	}{
		{"no session", guild, nil, "g1", tierMember, http.StatusUnauthorized},
		{"missing guild id", guild, &session.Claims{DiscordID: "owner"}, "", tierMember, http.StatusBadRequest},
		{"unknown guild", nil, &session.Claims{DiscordID: "owner"}, "g1", tierMember, http.StatusNotFound},
		{"stranger", guild, &session.Claims{DiscordID: "stranger"}, "g1", tierMember, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := echo.New()
			rec := httptest.NewRecorder()
			c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)
			if tc.user != nil {
				c.Set("user", tc.user)
			}
			_, _, err := authorizeGuild(c, &fakeConfigGuilds{guild: tc.guild}, noMembers{}, tc.guildID, tc.tier)
			if !errors.Is(err, ErrResponseWritten) {
				t.Fatalf("err = %v, want ErrResponseWritten", err)
			}
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantCode)
			}
		})
	}

	t.Run("owner passes", func(t *testing.T) {
		e := echo.New()
		c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
		c.Set("user", &session.Claims{DiscordID: "owner"})
		g, claims, err := authorizeGuild(c, &fakeConfigGuilds{guild: guild}, noMembers{}, "g1", tierOwner)
		if err != nil || g == nil || claims == nil {
			t.Fatalf("g=%v claims=%v err=%v", g, claims, err)
		}
	})
}
