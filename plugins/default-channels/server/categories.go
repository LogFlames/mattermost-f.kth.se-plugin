package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	categoryJobPrefix = "category_sync_"
	categoryPageSize  = 100
)

type categoryDirtyWork struct {
	ChannelID string
	TeamJoin  bool
	Action    string
	Users     map[string]bool
}

var errCategoryPaused = errors.New("category synchronization is disabled")

func (p *Plugin) checkCategoryJob(ctx context.Context, job *categoryJob) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	config := p.getConfiguration()
	if !config.CategoriesEnabled || (job.TeamJoin && !config.TeamJoinCategories_OnOffBool) {
		return errCategoryPaused
	}
	return nil
}

// Each request has its own key: hooks and commands must not overwrite a worker's
// progress. A team request expands into individual channel jobs. No credentials
// are stored here.
type categoryJob struct {
	TeamID         string `json:"team_id,omitempty"`
	ParentKey      string `json:"parent_key,omitempty"`
	RequesterID    string `json:"requester_id,omitempty"`
	ReplyChannelID string `json:"reply_channel_id,omitempty"`
	Reported       bool   `json:"reported,omitempty"`
	Done           bool   `json:"done,omitempty"`
	// A child that exhausted its retries stays Done so the parent can report it.
	Dropped  bool              `json:"dropped,omitempty"`
	Action   string            `json:"action,omitempty"`
	UserID   string            `json:"user_id,omitempty"`
	Cleaning bool              `json:"cleaning,omitempty"`
	Archived map[string]string `json:"archived,omitempty"`
	// Count acknowledged mutations, not attempts or already-correct placement.
	// API writes and KV saves are not atomic: a crash between them can undercount.
	Moved       int    `json:"moved,omitempty"`
	Created     int    `json:"created,omitempty"`
	Deleted     int    `json:"deleted,omitempty"`
	ChannelID   string `json:"channel_id"`
	OldName     string `json:"old_name"`
	NewName     string `json:"new_name"`
	OldUpdateAt int64  `json:"old_update_at"`
	CreatedAt   int64  `json:"created_at"`
	Confirmed   bool   `json:"confirmed"`
	NextAttempt int64  `json:"next_attempt"`
	Attempts    int    `json:"attempts"`
	Page        int    `json:"page"`
	Scanned     bool   `json:"scanned"`
	FixedScope  bool   `json:"fixed_scope,omitempty"`
	TeamJoin    bool   `json:"team_join,omitempty"`
	// A failed user remains here while subsequent members/pages are processed.
	// Save source IDs before moving so deletion can be retried after a crash.
	Pending map[string][]string `json:"pending"`
}

func (p *Plugin) forceSyncCategories(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	if args.TeamId == "" {
		response.Text = "Run /force_sync_categories from a team."
	} else if !p.API.HasPermissionToTeam(args.UserId, args.TeamId, model.PermissionManageTeam) {
		response.Text = "Only team admins can run /force_sync_categories."
	} else if len(strings.Fields(args.Command)) != 1 {
		response.Text = "Usage: `/force_sync_categories` (no arguments)."
	} else {
		job := &categoryJob{
			TeamID: args.TeamId, CreatedAt: time.Now().UnixMilli(),
			RequesterID: args.UserId, ReplyChannelID: args.ChannelId,
		}
		if err := p.saveCategoryJob(categoryJobPrefix+model.NewId(), job); err != nil {
			p.reportError("Cannot queue team category synchronization", "team_id", args.TeamId, "error", err)
			response.Text = "Could not queue category synchronization. Please try again."
		} else {
			response.Text = "Queued category synchronization for all members of this team's public and private channels with a default category. Empty categories associated with archived defaults will also be cleaned up. This runs in the background and overrides personal placement, including Favorites. You'll receive an ephemeral report here when it finishes."
		}
	}
	return response, nil
}

func (p *Plugin) ChannelWillBeUpdated(_ *plugin.Context, newChannel, oldChannel *model.Channel) (*model.Channel, string) {
	p.queueTownSquarePrune(newChannel, oldChannel)
	if reason := p.queueCategorySync(newChannel, oldChannel); reason != "" {
		return nil, reason
	}
	return p.hideJoinLeaveInNewTownSquare(newChannel, oldChannel), ""
}

func (p *Plugin) queueCategorySync(newChannel, oldChannel *model.Channel) string {
	if config := p.getConfiguration(); !config.CategoriesEnabled {
		return ""
	}
	if newChannel.DefaultCategoryName == oldChannel.DefaultCategoryName || newChannel.TeamId == "" ||
		(newChannel.Type != model.ChannelTypeOpen && newChannel.Type != model.ChannelTypePrivate) {
		return ""
	}
	job := &categoryJob{
		ChannelID: newChannel.Id, OldName: oldChannel.DefaultCategoryName, NewName: newChannel.DefaultCategoryName,
		OldUpdateAt: oldChannel.UpdateAt, CreatedAt: time.Now().UnixMilli(), Pending: make(map[string][]string),
	}
	if err := p.saveCategoryJob(categoryJobPrefix+model.NewId(), job); err != nil {
		p.reportError("Cannot queue default category synchronization", "channel_id", newChannel.Id, "error", err)
		return "Could not schedule the category update. Please try again."
	}
	return ""
}

func (p *Plugin) saveCategoryJob(key string, job *categoryJob) error {
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	if appErr := p.API.KVSet(key, data); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Plugin) queueMemberDefaultCategory(userID string, channel *model.Channel, teamJoin bool) error {
	if channel == nil || channel.DeleteAt != 0 || channel.DefaultCategoryName == "" ||
		(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
		return nil
	}
	if channel.Id == "" || userID == "" {
		return errors.New("category placement requires a channel and user")
	}
	p.markCategoryDirty(channel.Id, userID, teamJoin, "")
	return nil
}

// Membership intents stay in memory until the worker coalesces them into a durable channel job.
// An abrupt process exit before that flush can lose the buffered intents.
func (p *Plugin) markCategoryDirty(channelID, userID string, teamJoin bool, action string) {
	mode := action
	if mode == "" {
		mode = "member"
		if teamJoin {
			mode = "team"
		}
	}
	key := mode + "_" + channelID
	p.categoryDirtyLock.Lock()
	if p.categoryDirty == nil {
		p.categoryDirty = make(map[string]*categoryDirtyWork)
	}
	work := p.categoryDirty[key]
	if work == nil {
		work = &categoryDirtyWork{
			ChannelID: channelID, TeamJoin: teamJoin, Action: action, Users: make(map[string]bool),
		}
		p.categoryDirty[key] = work
	}
	if userID != "" {
		work.Users[userID] = true
	}
	p.categoryDirtyLock.Unlock()
}

func (p *Plugin) restoreCategoryDirty(key string, work *categoryDirtyWork) {
	p.categoryDirtyLock.Lock()
	defer p.categoryDirtyLock.Unlock()
	if p.categoryDirty == nil {
		p.categoryDirty = make(map[string]*categoryDirtyWork)
	}
	current := p.categoryDirty[key]
	if current == nil {
		p.categoryDirty[key] = work
		return
	}
	for userID := range work.Users {
		current.Users[userID] = true
	}
}

func (p *Plugin) flushCategoryDirtyJobs(ctx context.Context) {
	p.categoryDirtyLock.Lock()
	pending := p.categoryDirty
	p.categoryDirty = make(map[string]*categoryDirtyWork)
	p.categoryDirtyLock.Unlock()

	for key, work := range pending {
		if ctx.Err() != nil || p.checkCategoryJob(ctx, &categoryJob{TeamJoin: work.TeamJoin}) != nil {
			p.restoreCategoryDirty(key, work)
			continue
		}
		channel, appErr := p.API.GetChannel(work.ChannelID)
		if appErr != nil {
			if appErr.StatusCode == http.StatusNotFound {
				continue
			}
			p.reportError("Cannot load channel for category synchronization", "channel_id", work.ChannelID, "error", appErr)
			p.restoreCategoryDirty(key, work)
			continue
		}
		if channel == nil || channel.TeamId == "" ||
			(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
			continue
		}
		if work.Action == categoryCleanupLeave && channel.DefaultCategoryName == "" {
			continue
		}

		jobKey := categoryJobPrefix + "member_" + key
		job := &categoryJob{
			TeamID: channel.TeamId, ChannelID: channel.Id, NewName: channel.DefaultCategoryName,
			CreatedAt: time.Now().UnixMilli(), Confirmed: true, Scanned: true,
			FixedScope: true, TeamJoin: work.TeamJoin,
			Pending: make(map[string][]string, len(work.Users)),
		}
		if work.Action == categoryCleanupLeave {
			jobKey = categoryJobPrefix + "leave_" + channel.Id
			job.Action = categoryCleanupLeave
			job.OldName = channel.DefaultCategoryName
		}
		if data, err := p.API.KVGet(jobKey); err != nil {
			p.reportError("Cannot merge category synchronization work", "channel_id", channel.Id, "error", err)
			p.restoreCategoryDirty(key, work)
			continue
		} else if len(data) != 0 {
			if err := json.Unmarshal(data, job); err != nil {
				p.reportError("Cannot decode queued category synchronization", "channel_id", channel.Id, "error", err)
				p.restoreCategoryDirty(key, work)
				continue
			}
			if job.Pending == nil {
				job.Pending = make(map[string][]string)
			}
			// New intents get a fresh retry budget.
			job.Done, job.NextAttempt, job.Attempts = false, 0, 0
			if work.Action == categoryCleanupLeave {
				job.Action, job.TeamID, job.ChannelID = categoryCleanupLeave, channel.TeamId, channel.Id
				job.OldName = channel.DefaultCategoryName
			} else {
				job.TeamID, job.ChannelID, job.NewName = channel.TeamId, channel.Id, channel.DefaultCategoryName
				job.FixedScope, job.Scanned = true, true
			}
		}
		for userID := range work.Users {
			// Keep source category IDs recorded by an earlier partial move;
			// they are the only record of which categories still need cleanup.
			if _, pending := job.Pending[userID]; !pending {
				job.Pending[userID] = nil
			}
		}
		if err := p.saveCategoryJob(jobKey, job); err != nil {
			p.reportError("Cannot persist coalesced category synchronization", "channel_id", channel.Id, "error", err)
			p.restoreCategoryDirty(key, work)
		}
	}
}

func (p *Plugin) queueTeamJoinCategories(member *model.TeamMember) {
	channels, err := p.API.GetChannelsForTeamForUser(member.TeamId, member.UserId, false)
	if err != nil {
		p.reportError("Get channels for team join category synchronization failed", "team_id", member.TeamId, "user_id", member.UserId, "error", err)
		return
	}
	for _, channel := range channels {
		if err := p.queueMemberDefaultCategory(member.UserId, channel, true); err != nil {
			p.reportError("Queue team join category synchronization failed", "team_id", member.TeamId, "user_id", member.UserId, "channel_id", channel.Id, "error", err)
		}
	}
}

func (p *Plugin) categorySiteURL() (string, error) {
	config := p.API.GetConfig()
	if config == nil {
		return "", errors.New("Mattermost configuration is unavailable for category deletion")
	}
	siteURL := config.ServiceSettings.SiteURL
	if siteURL == nil || *siteURL == "" {
		return "", errors.New("SiteURL is required for category deletion")
	}
	u, err := url.Parse(*siteURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("SiteURL must be an absolute HTTP(S) URL without credentials, query, or fragment")
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		if !strings.EqualFold(u.Hostname(), "localhost") && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("SiteURL must use HTTPS for category deletion except on loopback")
		}
	}
	return strings.TrimRight(*siteURL, "/"), nil
}
