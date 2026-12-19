# Software Design Document (SDD)

## System Overview

GuildLogger2 uses a web frontend and API backend with MongoDB persistence and Discord integrations.

## High-Level Architecture

- Frontend: React + Vite
- Backend: Go + Echo
- Database: MongoDB
- Integrations: Discord OAuth2 and bot APIs

## Backend Design

### Application Wiring

- main entrypoint initializes app creation and graceful shutdown.
- app package configures middleware, CORS, DB lifecycle, and route registration.

### Package Responsibilities

- app/config: environment configuration
- app/db: Mongo connection and collection accessors
- app/discord: Discord OAuth2 client, bot API client, interaction webhook handlers, the shared event lifecycle service, the member stats read model, the OAuth token refresh service, the guild-wide notification service, and the member sync service
- app/middleware: JWT validation middleware
- app/repositories: data access interfaces and MongoDB implementations
- app/routes: HTTP route modules
- app/session: JWT signing, verification, and claims types

### Dual-Transport Event Lifecycle

GuildLogger exposes the same event domain through two interfaces: the Discord bot and the
REST API. Both are **transports over a single implementation**, `discord.EventService`.
Neither owns lifecycle logic.

```
Discord interactions ──┐
                       ├──▶ discord.EventService ──▶ repositories ──▶ MongoDB
REST /api/events/* ────┘             │
                                     └──▶ Discord REST (embeds, voice channels)
```

This matters because event state and Discord state must stay consistent. Creating an event
also posts an announcement message whose ID is stored on the event; RSVPs re-render that
embed; starting an event creates a voice channel; closing the channel deletes both the
channel and the event document. A transport that wrote the database directly would leave
Discord stale, so neither is permitted to.

`EventService` splits each operation into two phases:

| Phase | Methods | Cost | Used by |
|---|---|---|---|
| transition | `CreateEvent`, `SetRSVP`, `StartEvent`, `EndEvent`, `CloseEventChannel`, `AbortEvent` | fast, validated, DB-only | both; fits Discord's 3-second interaction deadline |
| effects | `ApplyStartEffects`, `ApplyEndEffects`, `ApplyCloseChannelEffects`, `ApplyAbortEffects`, `RefreshAnnouncement` | slow Discord API calls | Discord runs these in a goroutine after acknowledging; REST runs them inline |

The service lives in `app/discord` rather than a separate package so it can use the
unexported embed and button builders without exporting them, and because `app/routes`
already imports `app/discord` (no import cycle).

### Shared Read Models

Not every shared concern needs a lifecycle service. `EventService` exists because both
transports **mutate** state that must stay consistent with external Discord side effects.
Read-only features have no side effects to keep consistent — but the two transports must
still agree on what the data *means*.

Those use a **read model**: a single composition function with no writes, wrapped by
transport-specific presentation.

| | Lifecycle service | Read model |
|---|---|---|
| Example | `discord.EventService` | `discord.StatsService` |
| Problem | keep DB and Discord consistent on write | keep transports agreeing on a derived read |
| Structure | transition + effects phases | one composition function |
| Per-transport | error mapping, deadline handling | presentation only (embed vs JSON) |

`StatsService` composes a member's `MemberProfile` from the member record, the
`event_reports` aggregate, and the guild's mirrored role list (to resolve a rank ID into a
display name). It needs no bot client — only `MemberRepository` and `GuildRepository` — so
it is a read model despite living alongside the Discord code.

**Decision rule.** Two transports touching the same domain need shared code when they must
agree on either *state transitions plus side effects* (lifecycle service) or *derived data
semantics* (read model). Presentation always stays in the transport.

### Discord Token Refresh

Discord user access tokens expire after 7 days. `discord.TokenService` is the single way to
obtain a token for user-context Discord calls; handlers never read `user.AccessToken`
directly.

`ValidAccessToken(ctx, discordID)` returns the stored token when it is still good, and
otherwise refreshes it, persists the new pair, and returns the fresh one. A token within
5 minutes of expiry is treated as expired so it cannot die in flight. A zero
`tokenExpiresAt` — every user stored before expiry tracking existed — also counts as
expired, so those users self-heal on their next Discord call.

Discord **rotates the refresh token on every use**, so the whole pair must be persisted and
the old refresh token is dead the moment it is spent. Two concurrent refreshes would
therefore leave one request holding a token Discord has already invalidated, logging the
user out at random, so `TokenService` serializes refreshes per user and re-checks after
acquiring the lock.

Failures split by whether retrying could ever help:

| Condition | Error | HTTP |
|---|---|---|
| nothing stored | `ErrNoDiscordToken` | 401 with `reauth: true` |
| Discord rejected the grant (4xx — revoked or already rotated) | `ErrDiscordReauthRequired` | 401 with `reauth: true` |
| Discord unreachable or 5xx | passthrough | 502 |

A rejected grant is unrecoverable, so the stored credentials are cleared on the spot —
otherwise every subsequent request would retry a token that can never work again. The 401
is what invalidates the session client-side and sends the user back through OAuth.

### Event Lifecycle

```
open ──start──▶ active ──end──▶ closed ──close-channel──▶ (event document deleted)
  │
  └──abort──▶ (event document deleted, announcement replaced with a cancelled tombstone)
```

| Step | State change | Discord side effects |
|---|---|---|
| create | event written, status `open` | announcement embed posted; `announcementMessageId` stored |
| RSVP | roster lists updated | announcement embed re-rendered in place |
| abort | event deleted | Maybe RSVPs pinged with a new message; announcement rewritten to a cancelled tombstone with its buttons stripped |
| start | `open` → `active` | voice channel created under the configured category; host moved in; embed refreshed |
| end | `active` → `closed` | voice roster snapshotted to `voiceMemberIds`; embed refreshed to enable Close Channel |
| close-channel | event deleted | members returned to lobby; voice channel deleted |

While an event is `open` it is only a headcount — no voice channel exists yet, so the host's
only controls are Start Event and Abort. Abort is rejected once the event is `active`,
because a started event has a channel and attendees and must be ended so it produces a log.
An aborted event writes no `EventReport`: it never happened.

Editing a Discord message never re-triggers notifications, so the tombstone alone would not
reach anyone. Abort therefore posts a separate message mentioning the Maybe RSVPs, who are
the only group still waiting on the host's decision. Quick events have no Maybe list, so
this step is naturally skipped for them.

The event log is submitted separately through a signed one-time token
(`/api/event-log/submit`). The resulting `EventReport` is the permanent record and outlives
the event document, which is why closing the channel can safely delete the event.

### Authorization Model

JWT validation only proves *who* the caller is. Every guild-scoped and event-scoped endpoint
additionally resolves a membership tier via `getGuildMemberTier`:

| Tier | Source | Grants |
|---|---|---|
| `none` | not a synced member, or a member marked inactive | no access |
| `member` | synced active member | read guild data, RSVP, run the lifecycle on events they host |
| `moderator` | holds a role in `moderatorRoleIds` | write event logs, send mod mail, trigger notification runs |
| `owner` | guild owner | full access including configuration |

Host-only actions (start, end, abort, close-channel) check event ownership on top of the
tier check. A valid session alone is never sufficient to reach another guild's data. This
includes the dashboard, which exposes the member roster and event summaries and therefore
requires at least `member`.

**Where ownership comes from.** Everything above `member` hangs off `OwnerDiscordID`, so
connecting a guild is the highest-value step to attack. `POST /api/guilds/connect` therefore
requires the caller to own the Discord server or hold Administrator or Manage Server on it —
Discord reports both in the `guilds` OAuth scope — rather than merely belong to it. The
guild name comes from that same Discord response, not from the client.

**How fresh tiers are.** A member's tier is computed from role IDs mirrored from Discord by
`discord.MemberSyncService`, so a role removed in Discord keeps granting access until the next
sync. The sync therefore runs on demand (owner-triggered) *and* every 15 minutes for each
guild with the bot installed. A sync that receives zero members from Discord is treated as a
failed fetch: the bot is itself a member, so an empty list means the fetch is broken, and
reconciling against it would delete the whole roster.

**Tokens.** Session JWTs are pinned to HS256. A token with no `discordId`, or carrying the
`event_log` subject, is rejected as a session — otherwise an event-log token would parse as a
session with an empty identity. `GET /api/auth/users/:discordId` is self-only.

**Interaction webhook.** `POST /api/interactions` is authenticated by Discord's Ed25519
signature and fails closed: without `DISCORD_PUBLIC_KEY` every request is rejected, because an
unsigned endpoint would let anyone act as any Discord user. Signatures older than five
minutes are refused so a captured request cannot be replayed.

**Manual notifications.** `discord.NotificationService` sends guild-wide announcements for
both transports. Anniversary runs are claimed once per guild per UTC day before anything is
sent, so neither the REST endpoint, `/anniversary` nor the scheduled job can repeat them. The
REST trigger requires the `moderator` tier; the scheduled jobs are the only thing that spans guilds.

**Background jobs.** `scheduler.Scheduler` runs named jobs (`name`, `interval`, `run(ctx)`),
each on its own goroutine. Every job runs once at startup and then on its interval, a panic is
recovered and recorded as that job's error without touching the others, and `Status()` returns
`lastRunAt` / `lastError` per job. Services own their job definition: `event-reminders`
(every minute), `member-sync` (every 15 minutes) and `anniversaries` (hourly, across every
bot-installed guild; the once-per-day claim means only the first pass of a UTC day posts, and
a pass that delivers nothing releases its claim so the next hour retries). Jobs hold no
in-memory state, so they stay correct across restarts and across instances.

**Event reminders.** `discord.ReminderService` DMs "Maybe" attendees at T-1h. Time-driven work
keeps no state in memory: the `event-reminders` job asks Mongo for events
starting within the hour and atomically leases one (`reminderLeaseUntil`, `reminderAttempts`).
Each DM is recorded in `remindedIds`, and `reminderSentAt` is set once everyone is delivered or
3 attempts are used. A crash or restart therefore resumes without re-DMing anyone, and multiple
instances share the same lease. Reminders are automatic only and cover non-quick event types:
`CreateEvent` sets `reminderEnabled` to false for quick types. This assumes an always-on process: a host
that sleeps cannot run the scheduler, so on such a host an external cron would have to call
`RunDue`.

### Event Voice Permissions

When an event starts the bot creates a voice channel and gives the host a member-type
permission overwrite on it: View, Connect, Speak, Mute Members and Move Members.

The host also needs Move Members on the **lobby** channel to drag people from there into the
event channel, since Discord evaluates that permission per channel. That grant is temporary
and tracked on the event as `lobbyMoveChannelId`:

- granted by `EventService.GrantLobbyMove` when the event starts;
- revoked by `RevokeLobbyMove` when the event ends, when the channel is closed, and when a
  moderator deletes the event record;
- only the Move Members bit is added and removed, so any other overwrite the owner set for
  that member survives, and an explicit deny is never overridden;
- if the same host has another live event the grant is handed to it instead of being removed,
  so ending one event cannot strip them mid-way through another.

The ledger lives on the event because the lobby channel comes from guild config, which the
owner can change mid-event. If a revoke fails the ledger entry is kept and the error logged, so
the next lifecycle step retries; the residual risk is a host keeping Move Members on the lobby
if Discord is unreachable for every attempt, in which case the log names the user and channel.

The bot can only grant permissions it holds and can only edit channel overwrites with Manage
Roles, so the invite URL requests the full set (see `GET /api/guilds/:guildId/bot/invite-url`).

### Data Access Layering

GuildLogger2 uses the repository pattern to separate business logic from data access:

```
Route Handlers (app/routes) / Interaction Handlers (app/discord)
    ↓
Event Lifecycle Service (app/discord/event_service.go)
    ↓
Repository Interfaces (app/repositories)
    ↓
MongoDB Implementations (app/repositories)
    ↓
Collection Accessors (app/db/mongo_utils.go)
    ↓
MongoDB Driver & Database
```

Handlers that perform no Discord side effects (guild config, member sync, dashboards) call
repositories directly and skip the service layer.

**Benefits:**
- Route handlers call business-focused methods (e.g., `userRepo.FindByDiscordID()`) instead of BSON queries
- Repositories encapsulate all MongoDB query logic in one place
- Database utilities provide collection accessors as a single source of truth for collection names
- Testability: repository interfaces can be mocked for unit tests without touching the database

### Runtime

- Health endpoint supports readiness checks.
- CORS policy is environment-driven.
- Request logging and panic recovery middleware are enabled.

## Frontend Design

- Route-driven pages for auth, account, and operations.
- API client layer centralizes backend requests.
- Auth state managed in a shared context/provider.

### Session Expiry Handling

A 401 on any session-authenticated request ends the session. The response interceptor
clears the stored tokens and calls `notifySessionExpired()`, `AuthProvider` drops the user,
`ProtectedRoute` redirects to `/auth`, and the sign-in page explains why.

The signal is a DOM `CustomEvent` rather than a BroadcastChannel message because neither
BroadcastChannel nor the `storage` event fires in the context that triggered it — so the one
tab guaranteed not to hear about the 401 would be the tab that received it. The provider
re-broadcasts to other tabs after handling it locally.

401s from `/event-log/*` are excluded: those endpoints are guarded by a one-time signed
token, so their 401 means the link is stale, not that the user's login died. The request
interceptor attaches the session JWT to every request regardless of endpoint, so without
this exclusion a signed-in user opening an expired event-log link would be logged out.

Two causes produce two messages: an ordinary expired JWT gets a generic prompt, while a 401
carrying `reauth: true` (the stored Discord authorization was revoked and could not be
refreshed) surfaces the server's message, since re-authorizing Discord is a different
remedy than simply signing in again.

### Frontend Routes

| Path | Component | Access |
|---|---|---|
| `/` | Welcome | Public |
| `/auth` | Auth | Unauthenticated only |
| `/app` | Home | Protected |
| `/app/account` | Account | Protected |
| `/app/guilds` | Guilds | Protected |
| `/app/guilds/:guildId` | GuildDashboard | Protected |
| `/app/guilds/:guildId/events` | GuildEvents | Protected |

## Data Design

Primary identifiers:
- `guildId` — Discord guild snowflake ID
- `discordId` — Discord user snowflake ID
- `eventId` — MongoDB ObjectID

### Member Lifecycle Fields

The `Member` document tracks the full lifecycle of a guild member:

| Field | Type | Description |
|---|---|---|
| `discordJoinedAt` | time | When the member joined the Discord guild (from Discord API) |
| `firstSyncedAt` | time | When GuildLogger first recorded this member |
| `lastSyncedAt` | time | Updated on every sync pass that confirms the member is present |
| `deactivatedAt` | *time (nullable) | Set when status transitions to `inactive`; cleared on reactivation |
| `status` | string | `active` or `inactive` |
| `rankedRoleId` | string | The highest-position ranked role the member holds |

### Error Sentinels

Repositories expose typed error sentinels for expected domain failures:

- `ErrGuildAlreadyExists` — returned by `Create` when a guild with the same `guildId` already exists
- `ErrGuildNotFound` — returned by `Update` and all read-modify-write methods when the guild document is missing
- `ErrReportNotFound` — returned by `Update` and `Delete` when the event report document is missing

### EventReport Document

| Field | Type | Description |
|---|---|---|
| `id` | string (ObjectID hex) | Unique report identifier, generated on create |
| `eventId` | string (optional) | Links to a bot-managed `Event` document; absent for manual logs |
| `guildId` | string | Discord guild snowflake ID |
| `hostDiscordId` | string | Discord ID of the event host |
| `eventType` | string (optional) | Copied from the source event so the report keeps its identity after the event document is deleted; set manually for dashboard logs |
| `eventDate` | time | When the event occurred |
| `participantIds` | []string | Discord IDs of attendees |
| `summary` | []byte | Event wrap-up text, stored zlib-compressed in MongoDB |
| `submittedAt` | time | When the log was created |
| `submittedByDiscordId` | string | Discord ID of whoever submitted the log |
| `logsChannelId` | string (optional) | Channel holding this report's embed in the logs channel |
| `logsMessageId` | string (optional) | Discord message ID of that embed |

The `summary` field is compressed on write and decompressed on read inside the MongoDB repository. Callers always receive a plain string.

`logsChannelId` and `logsMessageId` let the dashboard keep Discord in sync: creating a log
posts an embed and stores its ID, editing a log edits that message in place (reposting if it
has gone missing), and deleting a log deletes the message.

### Key Workflows

1. Discord OAuth login
2. Guild connect and bot installation
3. Member sync: fetch from Discord → filter by active role → resolve ranked role → upsert → deactivate departed members
4. Event lifecycle: create → RSVP → start → end → submit log → close channel, driven identically from Discord buttons or the REST API. A host who posts a headcount and changes their mind aborts instead of starting, which deletes the event and leaves a cancelled tombstone in its place.
5. Scheduled reminders and anniversary notifications
6. Manual event log CRUD: moderator submits a log from the dashboard → stored as `EventReport` without a linked `eventId` → mirrored to the guild's logs channel as an embed that is kept in sync on edit and delete
7. Member merge (owner only): rewrite every report's `hostDiscordId`, `participantIds`, and `submittedByDiscordId` from an old Discord account to a replacement → carry over the earlier join date → delete the old member record. Reports naming both accounts drop the old ID instead of renaming it, so attendance is never double-counted.

## Deployment Model

- Local: Docker Compose for backend + mongo, local frontend dev server
- Production target: image-based deployment with managed secrets and persistent database

## Migration Notes

- Flask-to-Go migration is complete. The Go backend is the sole active runtime.
- Documentation describes current Go behavior only.
- Legacy Flask code is no longer referenced.
