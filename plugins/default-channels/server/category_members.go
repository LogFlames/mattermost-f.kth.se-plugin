package main

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/default-channels/server/sidebar"
	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Plugin) syncMemberCategory(ctx context.Context, rest *categoryREST, key string, job *categoryJob, teamID, userID string) error {
	if err := p.checkCategoryJob(ctx, job); err != nil {
		return err
	}

	if _, err := p.API.GetChannelMember(job.ChannelID, userID); err != nil {
		if err.StatusCode == http.StatusNotFound {
			return nil // The member left while the job was queued.
		}
		return err
	}
	categories, appErr := p.API.GetChannelSidebarCategories(userID, teamID)
	if appErr != nil {
		return appErr
	}
	if categories == nil {
		return errors.New("sidebar category lookup returned no result")
	}
	var target *model.SidebarCategoryWithChannels
	for _, category := range categories.Categories {
		if sidebar.Matches(category, job.NewName) {
			target = category
			break
		}
	}
	if target == nil {
		if job.NewName == "" {
			return errors.New("built-in Channels category is missing")
		}
		// Create an empty destination, then move both sides in a single update.
		if err := p.checkCategoryJob(ctx, job); err != nil {
			return err
		}
		target, appErr = p.API.CreateChannelSidebarCategory(userID, teamID, &model.SidebarCategoryWithChannels{
			SidebarCategory: model.SidebarCategory{UserId: userID, TeamId: teamID, Type: model.SidebarCategoryCustom, DisplayName: job.NewName},
			Channels:        []string{},
		})
		if appErr != nil {
			return appErr
		}
		if target == nil {
			return errors.New("sidebar category creation returned no result")
		}
		job.Created++
	}
	updates, pending := sidebar.Move(categories.Categories, target, job.ChannelID, job.OldName, job.Pending[userID])
	cleanupChanged := false
	if len(pending) > 0 {
		if job.Pending == nil {
			job.Pending = make(map[string][]string)
		}
		cleanupChanged = !slices.Equal(job.Pending[userID], pending)
		job.Pending[userID] = pending
	}
	if cleanupChanged {
		if err := p.saveCategoryJob(key, job); err != nil {
			return err
		}
	}
	if len(updates) != 0 {
		if err := p.checkCategoryJob(ctx, job); err != nil {
			return err
		}
		if _, appErr = p.API.UpdateChannelSidebarCategories(userID, teamID, updates); appErr != nil {
			return appErr
		}
		job.Moved++
	}
	// Re-read after the move: do not delete based on the earlier snapshot.
	categories, appErr = p.API.GetChannelSidebarCategories(userID, teamID)
	if appErr != nil {
		return appErr
	}
	if categories == nil {
		return errors.New("sidebar category recheck returned no result")
	}
	for _, category := range categories.Categories {
		if category == nil || category.Id == target.Id || category.Type != model.SidebarCategoryCustom ||
			!slices.Contains(job.Pending[userID], category.Id) {
			continue
		}
		// Sidebar categories include archived IDs even though the sidebar hides
		// them. Deleting their category removes assignments, not the channels;
		// restored channels will fall back to the built-in Channels category.
		hasActiveChannel := false
		for _, channelID := range category.Channels {
			channel, err := p.API.GetChannel(channelID)
			if err != nil {
				return err // Keep the category when its contents cannot be verified.
			}
			if channel == nil {
				return errors.New("sidebar channel lookup returned no result")
			}
			if channel.DeleteAt == 0 {
				hasActiveChannel = true
				break
			}
		}
		if !hasActiveChannel {
			if err := p.checkCategoryJob(ctx, job); err != nil {
				return err
			}
			deleted, err := rest.deleteCategory(ctx, userID, teamID, category.Id)
			if err != nil {
				return err
			}
			if deleted {
				job.Deleted++
			}
		}
	}
	return nil
}

func (p *Plugin) prepareMemberCategoryCleanup(job *categoryJob, teamID, userID string) error {
	categories, appErr := p.API.GetChannelSidebarCategories(userID, teamID)
	if appErr != nil {
		return appErr
	}
	if categories == nil {
		return errors.New("sidebar category lookup returned no result")
	}
	pending := sidebar.CleanupCandidates(categories.Categories, job.ChannelID, job.OldName, job.Pending[userID])
	if len(pending) > 0 {
		if job.Pending == nil {
			job.Pending = make(map[string][]string)
		}
		job.Pending[userID] = pending
	}
	return nil
}
