package sidebar

import (
	"slices"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

func Matches(category *model.SidebarCategoryWithChannels, name string) bool {
	if category == nil {
		return false
	}
	if name == "" {
		return category.Type == model.SidebarCategoryChannels
	}
	return category.Type == model.SidebarCategoryCustom && strings.EqualFold(category.DisplayName, name)
}

// CleanupCandidates returns custom categories that may become empty when
// channelID moves. Callers persist these IDs before changing sidebar state.
func CleanupCandidates(categories []*model.SidebarCategoryWithChannels, channelID, oldName string, pending []string) []string {
	for _, category := range categories {
		if category == nil || category.Type != model.SidebarCategoryCustom ||
			(!slices.Contains(category.Channels, channelID) && !strings.EqualFold(category.DisplayName, oldName)) ||
			slices.Contains(pending, category.Id) {
			continue
		}
		pending = append(pending, category.Id)
	}
	return pending
}

// Move prepares a batch update and records custom categories to recheck after
// the update. A category is never deleted based on this snapshot.
func Move(categories []*model.SidebarCategoryWithChannels, target *model.SidebarCategoryWithChannels, channelID, oldName string, pending []string) ([]*model.SidebarCategoryWithChannels, []string) {
	pending = CleanupCandidates(categories, channelID, oldName, pending)
	var updates []*model.SidebarCategoryWithChannels
	for _, category := range categories {
		if category == nil || category.Id == target.Id {
			continue
		}
		contains := slices.Contains(category.Channels, channelID)
		if contains {
			category.Channels = slices.DeleteFunc(category.Channels, func(id string) bool { return id == channelID })
			updates = append(updates, category)
		}
	}
	if !slices.Contains(target.Channels, channelID) {
		target.Channels = append([]string{channelID}, target.Channels...)
		updates = append(updates, target)
	}
	return updates, pending
}
