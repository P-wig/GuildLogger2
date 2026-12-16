import { api } from "./http";

export type GuildRole = {
  discordRoleId: string;
  name: string;
  position: number;
  type: string;
  appPermissions: string[];
  managed: boolean;
  isDefault: boolean;
};

export type LinkedGuild = {
  guildId: string;
  name: string;
  ownerDiscordId: string;
  botInstalled: boolean;
  isOwner: boolean;
  roles: GuildRole[];
  notificationConfig: {
    statusRoles: {
      activeRoleId: string;
      inactiveRoleId: string;
      moderatorRoleIds: string[];
    };
    milestoneNotifications: {
      enabled: boolean;
      notificationChannelId: string;
      anniversaryYears: number[];
    };
  };
  createdAt: string;
  updatedAt: string;
  eventConfig: {
    eventTypes: { name: string; channelId: string; isQuickEvent: boolean }[];
    voiceCategoryId: string;
    lobbyChannelId: string;
    logsChannelId: string;
    commandChannelId: string;
  };
};

export type DiscordGuild = {
  id: string;
  name: string;
  icon: string;
};

export type ConnectGuildRequest = {
  guildId: string;
};

export type GuildDashboardLeaderboardEntry = {
  discordId: string;
  eventsHosted: number;
  eventsAttended: number;
  score: number;
  lastHostedDate?: string;
  lastAttendedDate?: string;
  rank: number;
};

export type GuildDashboardMemberRow = {
  discordId: string;
  username: string;
  avatarHash: string;
  rankedRoleId: string;
  status: "active" | "inactive";
  discordJoinedAt: string;
  roleIds: string[];
  eventsHosted: number;
  eventsAttended: number;
  lastHostedDate?: string;
  lastAttendedDate?: string;
  isInactiveByCutoff: boolean;
};

export type GuildDashboardInactiveMember = {
  discordId: string;
  rankedRoleId: string;
  status: "active" | "inactive";
  discordJoinedAt: string;
  lastHostedDate?: string;
  lastAttendedDate?: string;
  lastActivityDate?: string;
  daysSinceActivity?: number;
};

export type GuildDashboardStats = {
  totalMembers: number;
  activeMembers: number;
  inactiveMembers: number;
  liveEvents: number;
  totalEvents: number;
  closedEvents: number;
  participationRate: number;
};

export type GuildDashboardEventRow = {
  id: string;
  eventId: string;
  hostDiscordId: string;
  eventDate: string;
  participantIds: string[];
  summary: string;
};

export type GuildDashboardResponse = {
  guild: LinkedGuild;
  stats: GuildDashboardStats;
  leaderboard: GuildDashboardLeaderboardEntry[];
  members: GuildDashboardMemberRow[];
  inactiveMembers: GuildDashboardInactiveMember[];
  events: GuildDashboardEventRow[];
};

export type GuildDashboardData = GuildDashboardResponse;

export type EventLog = {
  id: string;
  eventId: string;
  guildId: string;
  hostDiscordId: string;
  eventType?: string;
  eventDate: string;
  participantIds: string[];
  summary: string;
  submittedAt: string;
  submittedByDiscordId?: string;
};

export type ActiveEvent = {
  id: string;
  guildId: string;
  hostDiscordId: string;
  eventType: string;
  description: string;
  attendingIds: string[];
  maybeIds: string[];
  notAttendingIds: string[];
  scheduledAt: string;
  status: "open" | "active" | "closed";
  channelId: string;
  announcementMessageId?: string;
  capacity: number;
  createdAt: string;
  updatedAt: string;
};

export type SyncStatus = {
  memberCount: number;
  synced: boolean;
};

export const guildsApi = {
  getMyGuilds: () =>
    api.get<{ ok: boolean; guilds: LinkedGuild[] }>("/guilds"),

  getDiscordGuilds: () =>
    api.get<{ ok: boolean; guilds: DiscordGuild[] }>("/guilds/discord"),

  connectGuild: (payload: ConnectGuildRequest) =>
    api.post<{ ok: boolean; guild: LinkedGuild }>("/guilds/connect", payload),
  getBotInviteUrl: (guildId: string, redirectUri: string) =>
    api.get<{ ok: boolean; url: string }>(`/guilds/${guildId}/bot/invite-url`, {
      params: { redirectUri },
    }),
  installBot: (guildId: string) =>
    api.post<{ ok: boolean }>(`/guilds/${guildId}/bot/install`),
  verifyBotInstall: (guildId: string) =>
    api.post<{ ok: boolean }>(`/guilds/${guildId}/bot/verify`),
  getDashboard: (guildId: string) =>
    api.get<{ ok: boolean; dashboard: GuildDashboardResponse }>(
      `/guilds/${guildId}/dashboard`
    ),
  getMemberSyncStatus: (guildId: string) =>
    api.get<{ ok: boolean; memberCount: number; synced: boolean }>(
      `/guilds/${guildId}/members/sync-status`
    ),
  syncMembers: (guildId: string) =>
    api.post<{ ok: boolean; synced: number }>(`/guilds/${guildId}/members/sync`),
  mergeMembers: (guildId: string, payload: { fromDiscordId: string; toDiscordId: string }) =>
    api.post<{
      ok: boolean;
      result: { hostedTransferred: number; participationTransferred: number; duplicatesResolved: number };
    }>(`/guilds/${guildId}/members/merge`, payload),
  setMemberRole: (guildId: string, roleId: string) =>
    api.put<{ ok: boolean }>(`/guilds/${guildId}/config/member-role`, { roleId }),
  updateGuildConfig: (guildId: string, config: { activeRoleId: string; inactiveRoleId?: string; rankedRoleIds?: string[]; moderatorRoleIds?: string[] }) =>
    api.put<{ ok: boolean }>(`/guilds/${guildId}/config`, config),
  updateEventConfig: (guildId: string, config: { eventTypes: { name: string; channelId: string; isQuickEvent: boolean }[]; voiceCategoryId?: string; lobbyChannelId?: string; logsChannelId?: string; commandChannelId?: string }) =>
    api.put<{ ok: boolean }>(`/guilds/${guildId}/config/event`, config),
  deleteGuild: (guildId: string) =>
    api.delete<{ ok: boolean }>(`/guilds/${guildId}`),
  updateNotificationConfig: (guildId: string, config: { enabled: boolean; notificationChannelId: string; anniversaryYears: number[] }) =>
    api.put<{ ok: boolean }>(`/guilds/${guildId}/config/notifications`, config),
  runAnniversaries: (guildId: string) =>
    api.post<{ ok: boolean; notified: number; failed?: string[]; skipped?: string }>(
      "/notifications/members/anniversaries/run",
      { guildId }
    ),
  runReminders: (guildId: string) =>
    api.post<{ ok: boolean; processed: number; reminded: number; failed: string[] }>(
      "/notifications/events/reminders/run",
      { guildId }
    ),
  getEventLogs: (guildId: string) =>
    api.get<{ ok: boolean; logs: EventLog[] }>(`/guilds/${guildId}/event-logs`),
  createEventLog: (guildId: string, payload: { summary: string; eventDate: string; participantIds: string[]; hostDiscordId?: string; eventType?: string }) =>
    api.post<{ ok: boolean; log: EventLog }>(`/guilds/${guildId}/event-logs`, payload),
  updateEventLog: (guildId: string, logId: string, payload: { summary: string; eventDate: string; participantIds: string[]; hostDiscordId?: string; eventType?: string }) =>
    api.put<{ ok: boolean }>(`/guilds/${guildId}/event-logs/${logId}`, payload),
  deleteEventLog: (guildId: string, logId: string) =>
    api.delete<{ ok: boolean }>(`/guilds/${guildId}/event-logs/${logId}`),
  listActiveEvents: (guildId: string) =>
    api.get<{ ok: boolean; events: ActiveEvent[] }>(`/guilds/${guildId}/active-events`),
  deleteActiveEvent: (guildId: string, eventId: string) =>
    api.delete<{ ok: boolean }>(`/guilds/${guildId}/active-events/${eventId}`),
};