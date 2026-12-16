package repositories

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/P-wig/GuildLogger2/backend/app/db"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// MongoGuildRepository implements GuildRepository using MongoDB.
type MongoGuildRepository struct {
	database *mongo.Database
}

func NewMongoGuildRepository(database *mongo.Database) *MongoGuildRepository {
	return &MongoGuildRepository{database: database}
}

// EnsureIndexes creates required indexes for guild identity/config persistence.
func (r *MongoGuildRepository) EnsureIndexes(ctx context.Context) error {
	_, err := db.GuildsCollection(r.database).Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "guildId", Value: 1},
		},
		Options: options.Index().SetUnique(true).SetName("uniq_guild_id"),
	})
	return err
}

func (r *MongoGuildRepository) Create(ctx context.Context, guild *Guild) error {
	now := time.Now()
	guild.CreatedAt = now
	guild.UpdatedAt = now

	if guild.Roles == nil {
		guild.Roles = []GuildRole{}
	}
	if guild.NotificationConfig.MilestoneNotifications.AnniversaryYears == nil {
		guild.NotificationConfig.MilestoneNotifications.AnniversaryYears = []int{}
	}
	if guild.NotificationConfig.MilestoneNotifications.HostedEventCounts == nil {
		guild.NotificationConfig.MilestoneNotifications.HostedEventCounts = []int{}
	}
	if guild.NotificationConfig.MilestoneNotifications.AttendedEventCounts == nil {
		guild.NotificationConfig.MilestoneNotifications.AttendedEventCounts = []int{}
	}

	_, err := db.GuildsCollection(r.database).InsertOne(ctx, guild)
	if mongo.IsDuplicateKeyError(err) {
		return ErrGuildAlreadyExists
	}
	return err
}

func (r *MongoGuildRepository) FindByGuildID(ctx context.Context, guildID string) (*Guild, error) {
	var guild Guild
	err := db.GuildsCollection(r.database).FindOne(ctx, bson.M{"guildId": guildID}).Decode(&guild)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &guild, nil
}

func (r *MongoGuildRepository) FindByOwnerDiscordID(ctx context.Context, ownerDiscordID string) ([]Guild, error) {
	cursor, err := db.GuildsCollection(r.database).Find(ctx, bson.M{"ownerDiscordId": ownerDiscordID})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var guilds []Guild
	if err := cursor.All(ctx, &guilds); err != nil {
		return nil, err
	}
	return guilds, nil
}

func (r *MongoGuildRepository) FindByGuildIDs(ctx context.Context, guildIDs []string) ([]Guild, error) {
	if len(guildIDs) == 0 {
		return []Guild{}, nil
	}
	cursor, err := db.GuildsCollection(r.database).Find(ctx, bson.M{"guildId": bson.M{"$in": guildIDs}})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var guilds []Guild
	if err := cursor.All(ctx, &guilds); err != nil {
		return nil, err
	}
	return guilds, nil
}

func (r *MongoGuildRepository) FindBotInstalled(ctx context.Context) ([]Guild, error) {
	cursor, err := db.GuildsCollection(r.database).Find(ctx, bson.M{"botInstalled": true})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var guilds []Guild
	if err := cursor.All(ctx, &guilds); err != nil {
		return nil, err
	}
	return guilds, nil
}

// ClaimAnniversaryRun matches only when lastRunDay differs from day (a missing field also
// matches $ne), so exactly one concurrent caller wins a given day.
func (r *MongoGuildRepository) ClaimAnniversaryRun(ctx context.Context, guildID, day string) (bool, error) {
	const field = "notificationConfig.milestoneNotifications.lastRunDay"
	result, err := db.GuildsCollection(r.database).UpdateOne(
		ctx,
		bson.M{"guildId": guildID, field: bson.M{"$ne": day}},
		bson.M{"$set": bson.M{field: day}},
	)
	if err != nil {
		return false, err
	}
	return result.MatchedCount > 0, nil
}

func (r *MongoGuildRepository) ReleaseAnniversaryRun(ctx context.Context, guildID, day string) error {
	const field = "notificationConfig.milestoneNotifications.lastRunDay"
	_, err := db.GuildsCollection(r.database).UpdateOne(
		ctx,
		bson.M{"guildId": guildID, field: day},
		bson.M{"$unset": bson.M{field: ""}},
	)
	return err
}

func (r *MongoGuildRepository) Update(ctx context.Context, guildID string, guild *Guild) error {
	guild.UpdatedAt = time.Now()
	result := db.GuildsCollection(r.database).FindOneAndReplace(
		ctx,
		bson.M{"guildId": guildID},
		guild,
	)
	if errors.Is(result.Err(), mongo.ErrNoDocuments) {
		return ErrGuildNotFound
	}
	return result.Err()
}

func (r *MongoGuildRepository) Delete(ctx context.Context, guildID string) error {
	_, err := db.GuildsCollection(r.database).DeleteOne(ctx, bson.M{"guildId": guildID})
	return err
}

func (r *MongoGuildRepository) UpsertRole(ctx context.Context, guildID string, role GuildRole) error {
	guild, err := r.FindByGuildID(ctx, guildID)
	if err != nil {
		return err
	}
	if guild == nil {
		return ErrGuildNotFound
	}

	found := false
	for i := range guild.Roles {
		if guild.Roles[i].DiscordRoleID == role.DiscordRoleID {
			guild.Roles[i] = role
			found = true
			break
		}
	}
	if !found {
		guild.Roles = append(guild.Roles, role)
	}

	// Keep roles sorted by hierarchy (highest position first).
	sort.SliceStable(guild.Roles, func(i, j int) bool {
		return guild.Roles[i].Position > guild.Roles[j].Position
	})

	guild.UpdatedAt = time.Now()
	return r.Update(ctx, guildID, guild)
}

func (r *MongoGuildRepository) UpdateStatusRoleConfig(ctx context.Context, guildID string, cfg GuildStatusRoleConfig) error {
	guild, err := r.FindByGuildID(ctx, guildID)
	if err != nil {
		return err
	}
	if guild == nil {
		return ErrGuildNotFound
	}

	guild.NotificationConfig.StatusRoles = cfg
	guild.UpdatedAt = time.Now()

	return r.Update(ctx, guildID, guild)
}

func (r *MongoGuildRepository) SetBotInstalled(ctx context.Context, guildID string) error {
	now := time.Now()
	_, err := db.GuildsCollection(r.database).UpdateOne(
		ctx,
		bson.M{"guildId": guildID},
		bson.M{"$set": bson.M{
			"botInstalled":   true,
			"botInstalledAt": now,
			"updatedAt":      now,
		}},
	)
	return err
}

func (r *MongoGuildRepository) SetBotInstalledWithRoles(ctx context.Context, guildID string, roles []GuildRole) error {
	if roles == nil {
		roles = []GuildRole{}
	}

	now := time.Now()
	_, err := db.GuildsCollection(r.database).UpdateOne(
		ctx,
		bson.M{"guildId": guildID},
		bson.M{"$set": bson.M{
			"botInstalled":   true,
			"botInstalledAt": now,
			"roles":          roles,
			"updatedAt":      now,
		}},
	)
	return err
}

// UpdateConfigAndRoles atomically sets the guild's status role config and role type assignments.
func (r *MongoGuildRepository) UpdateConfigAndRoles(ctx context.Context, guildID string, cfg GuildStatusRoleConfig, roles []GuildRole) error {
	if roles == nil {
		roles = []GuildRole{}
	}
	now := time.Now()
	result, err := db.GuildsCollection(r.database).UpdateOne(
		ctx,
		bson.M{"guildId": guildID},
		bson.M{"$set": bson.M{
			"notificationConfig.statusRoles": cfg,
			"roles":                          roles,
			"updatedAt":                      now,
		}},
	)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return ErrGuildNotFound
	}
	return nil
}

// UpdateEventConfig saves the guild's event channel and event type list.
func (r *MongoGuildRepository) UpdateEventConfig(ctx context.Context, guildID string, cfg GuildEventConfig) error {
	now := time.Now()
	result, err := db.GuildsCollection(r.database).UpdateOne(
		ctx,
		bson.M{"guildId": guildID},
		bson.M{"$set": bson.M{
			"eventConfig": cfg,
			"updatedAt":   now,
		}},
	)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return ErrGuildNotFound
	}
	return nil
}

func (r *MongoGuildRepository) UpdateMilestoneSettings(ctx context.Context, guildID string, enabled bool, channelID string, years []int) error {
	if years == nil {
		years = []int{}
	}
	const base = "notificationConfig.milestoneNotifications."
	result, err := db.GuildsCollection(r.database).UpdateOne(
		ctx,
		bson.M{"guildId": guildID},
		bson.M{"$set": bson.M{
			base + "enabled":               enabled,
			base + "notificationChannelId": channelID,
			base + "anniversaryYears":      years,
			"updatedAt":                    time.Now(),
		}},
	)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return ErrGuildNotFound
	}
	return nil
}
