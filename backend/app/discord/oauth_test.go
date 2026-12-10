package discord

import "testing"

func TestCanManage(t *testing.T) {
	tests := []struct {
		name  string
		guild DiscordPartialGuild
		want  bool
	}{
		{"owner", DiscordPartialGuild{Owner: true, Permissions: "0"}, true},
		{"administrator", DiscordPartialGuild{Permissions: "8"}, true},
		{"manage server", DiscordPartialGuild{Permissions: "32"}, true},
		{"manage server among others", DiscordPartialGuild{Permissions: "3104"}, true},
		{"ordinary member", DiscordPartialGuild{Permissions: "1071698660929"}, false},
		{"no permissions", DiscordPartialGuild{Permissions: "0"}, false},
		{"missing permissions", DiscordPartialGuild{}, false},
		{"garbage permissions", DiscordPartialGuild{Permissions: "abc"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.guild.CanManage(); got != tt.want {
				t.Fatalf("CanManage() = %v, want %v", got, tt.want)
			}
		})
	}
}
