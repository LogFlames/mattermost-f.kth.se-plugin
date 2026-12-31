package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/kvutil"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

const defaultChannelJobPrefix = "default_channel_add_"
const defaultChannelCompletedSavePrefix = "default_channel_completed_save_"
const townSquarePrunePrefix = "town_square_prune_"
const defaultChannelDescription = "Default channels automatically add new team members. Setting a channel as default also adds all current team members."

// Default channels are a flat ID list. Categories belong to Mattermost's channels.
type defaultChannelList []string

func (ids *defaultChannelList) UnmarshalJSON(data []byte) error {
	var flat []string
	if err := json.Unmarshal(data, &flat); err != nil {
		return err
	}
	normalized := make(defaultChannelList, 0, len(flat))
	for _, id := range flat {
		if !slices.Contains(normalized, id) {
			normalized = append(normalized, id)
		}
	}
	*ids = normalized
	return nil
}

func (ids defaultChannelList) MarshalJSON() ([]byte, error) {
	if ids == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]string(ids))
}

type defaultChannelJob struct {
	TeamID, ChannelID           string
	RequesterID, ReplyChannelID string
	ConsoleSaveID               string
	Page                        int
	Scanned                     bool
	Pending                     []string
	NextAttempt                 int64
}

func (c *configuration) defaultChannelIDs() []string {
	return slices.Clone(c.DefaultChannels_Custom)
}

func (p *Plugin) defaultChannelCommand(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	fields := strings.Fields(args.Command)
	if args.TeamId == "" {
		response.Text = "Run /default_channel from a team."
	} else if !p.API.HasPermissionToTeam(args.UserId, args.TeamId, model.PermissionManageTeam) {
		response.Text = "Only team admins can run /default_channel."
	} else if len(fields) != 2 || (fields[1] != "set" && fields[1] != "unset" && fields[1] != "list") {
		response.Text = "Usage: `/default_channel set|unset|list`. Set and unset apply to the current channel."
	} else {
		// Serialize config read/modify/write and membership work across instances.
		// Do not hold configurationLock: SavePluginConfig invokes its change hook.
		lock, err := cluster.NewMutex(p.API, "default_channels")
		if err != nil {
			return nil, model.NewAppError("defaultChannelCommand", "plugin.default_channels.lock", nil, err.Error(), http.StatusInternalServerError)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := lock.LockWithContext(ctx); err != nil {
			response.Text = "Default channels are busy. Please try again."
			return response, nil
		}
		defer lock.Unlock()
		settings, config, err := p.persistedConfig()
		if err != nil {
			response.Text = "Could not read default channel configuration."
		} else if !config.DefaultChannels_OnOffBool {
			response.Text = "The Default Channels module is disabled. Ask a system admin to enable it in the plugin settings."
		} else if fields[1] == "list" {
			return p.listDefaultChannels(args.TeamId, config)
		} else {
			return p.setDefaultChannel(args, fields[1] == "set", settings, config)
		}
	}
	return response, nil
}

func (p *Plugin) listDefaultChannels(teamID string, config *configuration) (*model.CommandResponse, *model.AppError) {
	ids := config.defaultChannelIDs()
	townSquare, err := p.API.GetChannelByName(teamID, model.DefaultChannelName, false)
	if err != nil && err.StatusCode != http.StatusNotFound {
		return nil, err
	}
	if townSquare != nil && !slices.Contains(ids, townSquare.Id) {
		ids = append(ids, townSquare.Id)
	}
	var lines []string
	var builtInChannel string
	for _, id := range ids {
		channel, err := p.API.GetChannel(id)
		if err != nil {
			if err.StatusCode == http.StatusNotFound {
				continue
			}
			return nil, err
		}
		if !eligibleDefaultChannel(channel, teamID) {
			continue
		}
		category := channel.DefaultCategoryName
		if category == "" {
			category = "Channels"
		}
		category = strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "`", "\\`", "[", "\\[", "]", "\\]", "\n", " ", "\r", " ").Replace(category)
		entry := fmt.Sprintf("~%s (category: %s)", channel.Name, category)
		if channel.Name == model.DefaultChannelName {
			builtInChannel = "**Default channel (town-square):** " + entry
		} else {
			lines = append(lines, "* "+entry)
		}
	}
	sort.Strings(lines)
	text := defaultChannelDescription + "\n\nNo default channels are configured for this team."
	if len(lines) > 0 {
		text = defaultChannelDescription + "\n\n" + strings.Join(lines, "\n")
	}
	if builtInChannel != "" {
		text += "\n\n" + builtInChannel
	}
	return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: text}, nil
}

func eligibleDefaultChannel(channel *model.Channel, teamID string) bool {
	return channel.TeamId == teamID && channel.DeleteAt == 0 &&
		(channel.Type == model.ChannelTypeOpen || channel.Type == model.ChannelTypePrivate)
}

func (p *Plugin) setDefaultChannel(args *model.CommandArgs, set bool, settings map[string]any, config *configuration) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	channel, err := p.API.GetChannel(args.ChannelId)
	if err != nil {
		return nil, err
	}
	if channel == nil || channel.TeamId != args.TeamId || (set && !eligibleDefaultChannel(channel, args.TeamId)) {
		response.Text = "Use this command in an active public or private channel in this team."
		return response, nil
	}
	if set && channel.Name == model.DefaultChannelName {
		response.Text = "Town Square is always a default channel and cannot be set explicitly."
		return response, nil
	}
	exists := slices.Contains(config.defaultChannelIDs(), channel.Id)
	if exists == set {
		if set {
			response.Text = "This channel is already a default channel. No bulk addition was started."
		} else {
			response.Text = "This channel is not a default channel."
		}
		return response, nil
	}
	// Re-setting after an unset replaces any unfinished bulk pass rather than
	// resurrecting it alongside a second pass.
	key := defaultChannelJobPrefix + "bulk_" + channel.Id
	if set {
		// Persist the job first; the worker takes the same lock and verifies the
		// saved config. Failed config saves therefore cannot add any members.
		job := &defaultChannelJob{TeamID: args.TeamId, ChannelID: channel.Id, RequesterID: args.UserId, ReplyChannelID: args.ChannelId}
		if err := p.saveDefaultChannelJob(key, job); err != nil {
			return nil, err
		}
		config.DefaultChannels_Custom = append(config.DefaultChannels_Custom, channel.Id)
	} else {
		config.DefaultChannels_Custom = slices.DeleteFunc(config.DefaultChannels_Custom, func(id string) bool { return id == channel.Id })
	}
	if err := p.saveDefaultChannelIDs(settings, config.DefaultChannels_Custom); err != nil {
		if set {
			if deleteErr := p.API.KVDelete(key); deleteErr != nil {
				p.reportError("Delete uncommitted default channel job failed", "error", deleteErr)
			}
		}
		return nil, err
	}
	if args.UserId != "" {
		p.audit(fmt.Sprintf("User `%s` changed default channel `%s` in team `%s`: set=%t.", args.UserId, channel.Id, args.TeamId, set))
	}
	if set {
		response.Text = "This channel is now a default channel. Adding current team members in the background; you'll receive a completion message here. New team members will be added automatically."
		if args.UserId == "" {
			response.Text = "Default channel added. Current team members are being added in the background; new team members will be added automatically."
		}
	} else {
		response.Text = "This channel is no longer a default channel. Existing members have not been removed."
	}
	return response, nil
}

// persistedConfig reads persisted settings, not a potentially stale hook snapshot.
func (p *Plugin) persistedConfig() (map[string]any, *configuration, error) {
	settings := maps.Clone(p.API.GetPluginConfig())
	var config configuration
	data, err := json.Marshal(settings)
	if err == nil {
		err = json.Unmarshal(data, &config)
	}
	return settings, &config, err
}

// saveDefaultChannelIDs replaces the configured default channels in settings
// and saves them. Callers must hold the "default_channels" mutex.
func (p *Plugin) saveDefaultChannelIDs(settings map[string]any, channelIDs []string) *model.AppError {
	// The System Console lowercases schema keys. Remove other spellings to
	// avoid ambiguous duplicate keys when LoadPluginConfiguration folds case.
	for key := range settings {
		if strings.EqualFold(key, "defaultchannels_custom") {
			delete(settings, key)
		}
	}
	// Keep plugin RPC values generic: gob does not register our named Go types.
	ids := make([]any, len(channelIDs))
	for i, id := range channelIDs {
		ids[i] = id
	}
	settings["defaultchannels_custom"] = ids
	return p.API.SavePluginConfig(settings)
}

// queueTownSquarePrune is called before a rename commits, so the worker
// rechecks the channel before removing it from the configured defaults.
func (p *Plugin) queueTownSquarePrune(newChannel, oldChannel *model.Channel) {
	config := p.getConfiguration()
	if newChannel.Name != model.DefaultChannelName || oldChannel.Name == model.DefaultChannelName ||
		!config.DefaultChannels_OnOffBool || !slices.Contains(config.DefaultChannels_Custom, newChannel.Id) {
		return
	}
	if err := p.API.KVSet(townSquarePrunePrefix+newChannel.Id, []byte{1}); err != nil {
		p.reportError("Queue Town Square default channel removal failed", "channel_id", newChannel.Id, "error", err)
	}
}

// runTownSquarePrunes removes configured default channels that became a
// team's Town Square, which is always a default channel.
func (p *Plugin) runTownSquarePrunes(ctx context.Context) {
	keys, err := kvutil.ListKeys(p.API, townSquarePrunePrefix, 100)
	if err != nil {
		p.reportError("List Town Square default channel removals failed", "error", err)
		return
	}
	if len(keys) == 0 {
		return
	}
	lock, err := cluster.NewMutex(p.API, "default_channels")
	if err != nil {
		p.reportError("Create default channel lock failed", "error", err)
		return
	}
	lockCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if lock.LockWithContext(lockCtx) != nil {
		return
	}
	defer lock.Unlock()
	settings, config, readErr := p.persistedConfig()
	if readErr != nil {
		p.reportError("Read default channel configuration failed", "error", readErr)
		return
	}
	ids := config.defaultChannelIDs()
	var removed []string
	for _, key := range keys {
		channelID := strings.TrimPrefix(key, townSquarePrunePrefix)
		channel, err := p.API.GetChannel(channelID)
		if err != nil && err.StatusCode != http.StatusNotFound {
			// Retry on the next tick.
			return
		}
		if err == nil && channel != nil && channel.Name == model.DefaultChannelName && slices.Contains(ids, channelID) {
			ids = slices.DeleteFunc(ids, func(id string) bool { return id == channelID })
			removed = append(removed, channelID)
		}
	}
	if len(removed) > 0 {
		if err := p.saveDefaultChannelIDs(settings, ids); err != nil {
			p.reportError("Remove Town Square from default channels failed", "error", err)
			return
		}
		p.audit(fmt.Sprintf("Removed default channels that became Town Square: `%s`.", strings.Join(removed, "`, `")))
	}
	for _, key := range keys {
		if err := p.API.KVDelete(key); err != nil {
			p.reportError("Delete Town Square default channel removal failed", "error", err)
		}
	}
}

func (p *Plugin) saveDefaultChannelJob(key string, job *defaultChannelJob) *model.AppError {
	data, err := json.Marshal(job)
	if err != nil {
		return model.NewAppError("saveDefaultChannelJob", "plugin.default_channels.encode", nil, err.Error(), http.StatusInternalServerError)
	}
	return p.API.KVSet(key, data)
}

func (p *Plugin) UserHasJoinedTeam(_ *plugin.Context, member *model.TeamMember, _ *model.User) {
	if member == nil || member.DeleteAt != 0 {
		return
	}
	config := p.getConfiguration()
	if config.CategoriesEnabled && config.TeamJoinCategories_OnOffBool {
		p.queueTeamJoinCategories(member)
	}
	if !config.DefaultChannels_OnOffBool {
		return
	}
	for _, id := range config.defaultChannelIDs() {
		// Eligibility is checked by the worker; a failed lookup must not lose
		// this join event. Scanned means only this member needs processing.
		job := &defaultChannelJob{TeamID: member.TeamId, ChannelID: id, Scanned: true, Pending: []string{member.UserId}}
		if err := p.saveDefaultChannelJob(defaultChannelJobPrefix+model.NewId(), job); err != nil {
			p.reportError("Queue default channels for team join failed", "team_id", member.TeamId, "user_id", member.UserId, "error", err)
		}
	}
}

func (p *Plugin) runDefaultChannelJobs(ctx context.Context) {
	keys, err := kvutil.ListKeys(p.API, defaultChannelJobPrefix, 100)
	if err != nil {
		p.reportError("List default channel jobs failed", "error", err)
		return
	}
	for _, key := range keys {
		if ctx.Err() != nil {
			return
		}
		if config := p.getConfiguration(); !config.DefaultChannels_OnOffBool {
			return
		}
		if err := p.processDefaultChannelJob(ctx, key); err != nil {
			p.reportError("Default channel addition will retry", "key", key, "error", err)
		}
	}
}

func (p *Plugin) processDefaultChannelJob(ctx context.Context, key string) error {
	lock, err := cluster.NewMutex(p.API, "default_channels")
	if err != nil {
		return err
	}
	if err := lock.LockWithContext(ctx); err != nil {
		return err
	}
	defer lock.Unlock()
	data, appErr := p.API.KVGet(key)
	if appErr != nil {
		return appErr
	}
	if len(data) == 0 {
		return nil
	}
	var job defaultChannelJob
	if err := json.Unmarshal(data, &job); err != nil {
		return err
	}
	if time.Now().UnixMilli() < job.NextAttempt {
		return nil
	}
	// Read the current persisted settings under the command's lock, including
	// after a restart or on a different node before its config hook has run.
	configData, err := json.Marshal(p.API.GetPluginConfig())
	if err != nil {
		return err
	}
	var config configuration
	if err := json.Unmarshal(configData, &config); err != nil {
		return err
	}
	if !config.DefaultChannels_OnOffBool {
		return nil // Pause queued work while the module is disabled.
	}
	channel, appErr := p.API.GetChannel(job.ChannelID)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		return appErr
	}
	if appErr != nil || !eligibleDefaultChannel(channel, job.TeamID) || !slices.Contains(config.defaultChannelIDs(), job.ChannelID) {
		if err := p.API.KVDelete(key); err != nil {
			return err
		}
		return nil
	}
	if !job.Scanned {
		users, err := p.API.GetUsersInTeam(job.TeamID, job.Page, 100)
		if err != nil {
			return err
		}
		for _, user := range users {
			if user.DeleteAt == 0 && !slices.Contains(job.Pending, user.Id) {
				job.Pending = append(job.Pending, user.Id)
			}
		}
		job.Page++
		job.Scanned = len(users) < 100
		if err := p.saveDefaultChannelJob(key, &job); err != nil {
			return err
		}
	}
	// Bound each pass so failed users don't block later pages or commands.
	pending := append([]string(nil), job.Pending...)
	for _, userID := range pending[:min(100, len(pending))] {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if current := p.getConfiguration(); !current.DefaultChannels_OnOffBool {
			return nil
		}
		if err := p.addDefaultChannelMember(&job, userID); err != nil {
			p.reportError("Add default channel member failed", "channel_id", job.ChannelID, "user_id", userID, "error", err)
			// Rotate failed users behind members not yet attempted.
			job.Pending = append(slices.DeleteFunc(job.Pending, func(id string) bool { return id == userID }), userID)
		} else {
			job.Pending = slices.DeleteFunc(job.Pending, func(id string) bool { return id == userID })
		}
		if err := p.saveDefaultChannelJob(key, &job); err != nil {
			return err
		}
	}
	if job.Scanned && len(job.Pending) == 0 {
		if job.RequesterID != "" {
			if p.API.SendEphemeralPost(job.RequesterID, &model.Post{
				UserId: p.pluginBot.UserId, ChannelId: job.ReplyChannelID,
				Message: "Default channel setup complete. All current active team members have been added to ~" + channel.Name + ".",
			}) == nil {
				return fmt.Errorf("could not deliver default channel completion message")
			}
		}
		if job.ConsoleSaveID != "" {
			// Keep one receipt per channel so a retried console Save cannot restart
			// an already completed backfill after a lost HTTP response.
			if err := p.API.KVSet(defaultChannelCompletedSavePrefix+job.ChannelID, []byte(job.ConsoleSaveID)); err != nil {
				return err
			}
		}
		if err := p.API.KVDelete(key); err != nil {
			return err
		}
		return nil
	}
	if job.Scanned {
		job.NextAttempt = time.Now().Add(30 * time.Second).UnixMilli()
	}
	if err := p.saveDefaultChannelJob(key, &job); err != nil {
		return err
	}
	return nil
}

func (p *Plugin) addDefaultChannelMember(job *defaultChannelJob, userID string) *model.AppError {
	member, err := p.API.GetTeamMember(job.TeamID, userID)
	if err != nil {
		if err.StatusCode == http.StatusNotFound {
			return nil
		}
		return err
	}
	if member.DeleteAt != 0 {
		return nil
	}
	user, err := p.API.GetUser(userID)
	if err != nil {
		if err.StatusCode == http.StatusNotFound {
			return nil
		}
		return err
	}
	if user.DeleteAt != 0 {
		return nil
	}
	_, err = p.API.AddUserToChannel(job.ChannelID, userID, p.pluginBot.UserId)
	return err
}
