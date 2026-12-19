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

// A denial must be a non-nil error so the handler stops. Returning c.JSON(...) from the helper
// was nil on success, which let every handler carry on after a 401/403/404.
func TestAuthorizeGuildDenialReturnsAnError(t *testing.T) {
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
			c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
			if tc.user != nil {
				c.Set("user", tc.user)
			}
			_, _, err := authorizeGuild(c, &fakeConfigGuilds{guild: tc.guild}, noMembers{}, tc.guildID, tc.tier)
			var ae *apiError
			if !errors.As(err, &ae) || ae.status != tc.wantCode {
				t.Fatalf("err = %v, want apiError with status %d", err, tc.wantCode)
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
