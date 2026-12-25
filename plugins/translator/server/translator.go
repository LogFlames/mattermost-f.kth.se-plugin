package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mistral"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
)

type translatorChannel struct {
	Name                 string   `json:"name"`
	ChannelIDs           []string `json:"channel_ids"`
	Delivery             string   `json:"delivery"`
	AddToChannelIDs      []string `json:"add_to_channel_ids"`
	MuteAddedChannels    bool     `json:"mute_added_channels"`
	DirectMessagePrefix  string   `json:"direct_message_prefix"`
	MistralModelOverride string   `json:"model-override"`
}

func (p *Plugin) translatorEnabled() bool {
	config := p.getConfiguration()
	return config.TranslatorBot_OnOffBool
}

/* Checks that required fields are set and non-conflicting. Note: this validation is also performed in the webapp. */
func validateTranslatorConfiguration(configuration *configuration) error {
	seen := make(map[string]struct{})
	for index, channel := range configuration.TranslatorBot_Custom_ChannelList {
		if strings.TrimSpace(channel.Name) == "" {
			return fmt.Errorf("translator channel %d has no identifying name", index+1)
		}
		if len(channel.ChannelIDs) == 0 {
			return fmt.Errorf("translator channel %d has no channel IDs", index+1)
		}

		for _, id := range channel.ChannelIDs {
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("translator channel %d has an empty channel ID", index+1)
			}
			if _, ok := seen[id]; ok {
				return fmt.Errorf("translator channel list contains duplicate channel ID %q", id)
			}
			seen[id] = struct{}{}
		}

		if channel.Delivery != "reply" && channel.Delivery != "dm" {
			return fmt.Errorf("translator channel %q has invalid delivery %q; expected reply or dm", channel.Name, channel.Delivery)
		}
		if channel.Delivery == "dm" && strings.TrimSpace(channel.DirectMessagePrefix) == "" {
			return fmt.Errorf("translator channel %q requires a direct-message prefix", channel.Name)
		}
	}
	return nil
}

/* If a message is sent in a channel with autotranslation configured, translate it. */
func (p *Plugin) translatorMessageHasBeenPosted(post *model.Post) {
	configuration := p.getConfiguration()
	if post == nil || post.UserId == p.translatorBot.UserId {
		return
	}

	var channelConfiguration *translatorChannel
OuterLoop:
	for index := range configuration.TranslatorBot_Custom_ChannelList {
		for _, id := range configuration.TranslatorBot_Custom_ChannelList[index].ChannelIDs {
			if id == post.ChannelId {
				channelConfiguration = &configuration.TranslatorBot_Custom_ChannelList[index]
				break OuterLoop
			}
		}
	}
	if channelConfiguration == nil {
		return
	}
	// Letting the translator translate posts in channels it is not a member in is quite invisible behavior: this suggests that the translator should be a member of the channel, so we warn if it is not.
	if !p.translatorBotIsMember(post.ChannelId) {
		p.translatorError("translator bot is not a member of the configured channel", fmt.Errorf("translator bot is not a member of channel %s", post.ChannelId), "channel_id", post.ChannelId)
	}
	if post.UserId == p.translatorBot.UserId || strings.HasPrefix(post.Type, "system") ||
		post.RootId != "" || strings.TrimSpace(post.Message) == "" {
		return
	}

	for _, addToChannelID := range channelConfiguration.AddToChannelIDs {
		if !p.translatorEnabled() {
			return
		}
		if strings.TrimSpace(addToChannelID) != "" {
			p.addTranslationAuthorToChannel(addToChannelID, post.UserId, channelConfiguration.MuteAddedChannels)
		}
	}

	translation, err := p.translate(post.Message, configuration, channelConfiguration.MistralModelOverride)
	if !p.translatorEnabled() {
		return
	}
	if err != nil {
		p.translatorErrorWithChannel("translate post", err, configuration.TranslatorBot_ErrorChannelID, "channel_id", post.ChannelId, "post_id", post.Id)
		p.notifyTranslationFailure(post.UserId, post, channelConfiguration.Delivery)
		return
	}
	p.deliverTranslation(post, translation, *channelConfiguration, configuration)
}

func (p *Plugin) addTranslationAuthorToChannel(channelID, userID string, mute bool) {
	if mute {
		// Adding an existing member succeeds too; don't reset their mute preference.
		_, err := p.API.GetChannelMember(channelID, userID)
		if err == nil {
			return
		}
		if err.StatusCode != http.StatusNotFound {
			p.translatorError("check message author membership before muting", err, "channel_id", channelID, "user_id", userID)
			mute = false
		}
	}
	if !p.translatorEnabled() {
		return
	}
	if _, err := p.API.AddUserToChannel(channelID, userID, p.translatorBot.UserId); err != nil {
		p.translatorError("add message author to configured channel", err, "channel_id", channelID, "user_id", userID)
		return
	}
	if mute && p.translatorEnabled() {
		if _, err := p.API.UpdateChannelMemberNotifications(channelID, userID, map[string]string{
			model.MarkUnreadNotifyProp: model.ChannelMarkUnreadMention,
		}); err != nil {
			p.translatorError("mute auto-added channel for message author", err, "channel_id", channelID, "user_id", userID)
		}
	}
}

func (p *Plugin) translatorReactionHasBeenAdded(reaction *model.Reaction) {
	configuration := p.getConfiguration()
	if reaction == nil ||
		reaction.EmojiName != "english" || reaction.UserId == p.translatorBot.UserId ||
		!p.translatorBotIsMember(reaction.ChannelId) ||
		contains(configuration.TranslatorBot_Custom_ExcludedChannels, reaction.ChannelId) {
		return
	}
	reactions, appErr := p.API.GetReactions(reaction.PostId)
	if appErr != nil {
		p.translatorError("get post reactions", appErr, "channel_id", reaction.ChannelId, "post_id", reaction.PostId)
		return
	}
	for _, existing := range reactions {
		if existing.UserId == p.translatorBot.UserId {
			return
		}
	}
	marker := &model.Reaction{
		UserId: p.translatorBot.UserId, PostId: reaction.PostId, EmojiName: "english",
	}
	if _, err := p.API.AddReaction(marker); err != nil {
		p.translatorError("mark post as translated", err, "channel_id", reaction.ChannelId, "post_id", reaction.PostId)
		return
	}
	completed := false
	defer func() {
		if !completed {
			if err := p.API.RemoveReaction(marker); err != nil {
				p.translatorError("remove unfinished translation marker", err, "channel_id", reaction.ChannelId, "post_id", reaction.PostId)
			}
		}
	}()

	post, appErr := p.API.GetPost(reaction.PostId)
	if appErr != nil || post == nil || strings.TrimSpace(post.Message) == "" {
		if appErr != nil {
			p.translatorError("get reaction target post", appErr, "channel_id", reaction.ChannelId, "post_id", reaction.PostId)
		}
		return
	}
	translation, err := p.translate(post.Message, configuration, "")
	if !p.translatorEnabled() {
		return
	}
	if err != nil {
		p.translatorErrorWithChannel("translate reaction target", err, configuration.TranslatorBot_ErrorChannelID, "channel_id", reaction.ChannelId, "post_id", reaction.PostId)
		p.notifyTranslationFailure(reaction.UserId, post, "dm")
		return
	}
	// Re-read the post so an edit or deletion during translation is not overwritten.
	current, appErr := p.API.GetPost(reaction.PostId)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		p.translatorError("re-read reaction target post", appErr, "channel_id", reaction.ChannelId, "post_id", reaction.PostId)
		p.sendTranslationNotice(reaction.UserId, post, "dm",
			"Could not check the post after translation, so the translation was not added. React again to retry.")
		return
	}
	if appErr != nil || current == nil || current.DeleteAt != 0 ||
		current.EditAt != post.EditAt || current.Message != post.Message {
		p.sendTranslationNotice(reaction.UserId, post, "dm",
			"This post was edited or deleted while it was being translated, so the translation was not added. React again to translate the current version.")
		return
	}
	post = current
	quoted := "> ###### :english: Translation by @translator-bot\n>\n"
	for _, line := range strings.Split(translation, "\n") {
		quoted += "> " + line + "\n"
	}
	post.Message += "\n\n" + quoted
	if _, appErr = p.API.UpdatePost(post); appErr != nil {
		p.translatorError("update reaction target post", appErr, "channel_id", post.ChannelId, "post_id", post.Id)
		return
	}
	completed = true
	p.translatorAudit(post, configuration)
}

func (p *Plugin) translatorBotIsMember(channelID string) bool {
	if p.translatorBot.UserId == "" {
		return false
	}
	_, err := p.API.GetChannelMember(channelID, p.translatorBot.UserId)
	return err == nil
}

func (p *Plugin) translate(message string, configuration *configuration, modelOverride string) (string, error) {
	if strings.TrimSpace(configuration.TranslatorBot_SystemPrompt) == "" {
		return "", fmt.Errorf("Mistral system prompt is not configured")
	}
	if strings.TrimSpace(configuration.TranslatorBot_UserPrompt) == "" {
		return "", fmt.Errorf("Mistral user prompt is not configured")
	}
	if strings.TrimSpace(configuration.TranslatorBot_Dictionary) == "" {
		return "", fmt.Errorf("Translator dictionary is not configured")
	}

	userPrompt := strings.ReplaceAll(configuration.TranslatorBot_UserPrompt, "{message}", message)
	if userPrompt == configuration.TranslatorBot_UserPrompt {
		userPrompt += message
	}
	model := configuration.TranslatorBot_MistralModel
	if modelOverride != "" && modelOverride != model.ID {
		model = mistral.ModelSettings{ID: modelOverride}
	}
	client := mistral.NewClient(configuration.TranslatorBot_APIKey, model)
	client.LogError = func(message string, fields ...any) { p.API.LogError(message, fields...) }
	return client.Complete(context.Background(),
		configuration.TranslatorBot_SystemPrompt+"\n"+configuration.TranslatorBot_Dictionary,
		userPrompt,
	)
}

func (p *Plugin) notifyTranslationFailure(userID string, post *model.Post, delivery string) {
	p.sendTranslationNotice(userID, post, delivery, "The translation of this post could not be produced. Please contact the Mattermost administrators for assistance.")
}

func (p *Plugin) sendTranslationNotice(userID string, post *model.Post, delivery, message string) {
	if permalink := p.postPermalink(post); permalink != "" {
		message += " [View the post](" + permalink + ")."
	}

	switch delivery {
	case "reply":
		if p.API.SendEphemeralPost(userID, &model.Post{
			UserId: p.translatorBot.UserId, ChannelId: post.ChannelId, RootId: post.Id, Message: message,
		}) == nil {
			p.translatorError("notify user about translation", fmt.Errorf("send ephemeral reply failed"), "user_id", userID, "post_id", post.Id)
		}
	case "dm":
		dm, err := p.API.GetDirectChannel(userID, p.translatorBot.UserId)
		if err != nil {
			p.translatorError("get translation failure direct-message channel", err, "user_id", userID, "post_id", post.Id)
			return
		}
		if p.API.SendEphemeralPost(userID, &model.Post{
			UserId: p.translatorBot.UserId, ChannelId: dm.Id, Message: message,
		}) == nil {
			p.translatorError("notify user about translation", fmt.Errorf("send ephemeral direct message failed"), "user_id", userID, "post_id", post.Id)
		}
	default:
		p.translatorError("notify user about translation", fmt.Errorf("unsupported delivery mode %q", delivery), "user_id", userID, "post_id", post.Id)
	}
}

func postPermalink(siteURL, teamName, postID string) string {
	if !model.IsValidId(postID) {
		return ""
	}
	u, err := url.Parse(strings.TrimRight(siteURL, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	path := "/pl/" + postID
	if teamName != "" {
		path = "/" + url.PathEscape(teamName) + path
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	return u.String()
}

func (p *Plugin) postPermalink(post *model.Post) string {
	if post == nil {
		return ""
	}
	config := p.API.GetConfig()
	if config == nil || config.ServiceSettings.SiteURL == nil {
		return ""
	}
	teamName := ""
	channel, appErr := p.API.GetChannel(post.ChannelId)
	if appErr != nil || channel == nil {
		return ""
	}
	if channel.TeamId != "" {
		team, appErr := p.API.GetTeam(channel.TeamId)
		if appErr != nil || team == nil {
			return ""
		}
		teamName = team.Name
	}
	return postPermalink(*config.ServiceSettings.SiteURL, teamName, post.Id)
}

func (p *Plugin) deliverTranslation(post *model.Post, translation string, channel translatorChannel, configuration *configuration) {
	switch channel.Delivery {
	case "reply":
		if _, err := p.API.CreatePost(&model.Post{
			UserId: p.translatorBot.UserId, ChannelId: post.ChannelId, RootId: post.Id, Message: translation,
		}); err != nil {
			p.translatorError("create translation reply", err, "channel_id", post.ChannelId, "post_id", post.Id)
			return
		}
	case "dm":
		dm, err := p.API.GetDirectChannel(post.UserId, p.translatorBot.UserId)
		if err != nil {
			p.translatorError("get translation direct-message channel", err, "user_id", post.UserId, "post_id", post.Id)
			return
		}
		for _, message := range []string{channel.DirectMessagePrefix, translation} {
			if !p.translatorEnabled() {
				return
			}
			if _, appErr := p.API.CreatePost(&model.Post{
				UserId: p.translatorBot.UserId, ChannelId: dm.Id, Message: message,
			}); appErr != nil {
				p.translatorError("create translation direct message", appErr, "user_id", post.UserId, "post_id", post.Id)
				return
			}
		}
	default:
		p.translatorError("deliver translation", fmt.Errorf("unsupported delivery mode %q", channel.Delivery), "channel_id", post.ChannelId, "post_id", post.Id)
		return
	}
	p.translatorAudit(post, configuration)
}

func (p *Plugin) translatorAudit(post *model.Post, configuration *configuration) {
	message := fmt.Sprintf("Translated post `%s` in channel `%s`.", post.Id, post.ChannelId)
	if err := reporting.AuditAll(p.API, p.translatorBot.UserId, configuration.TranslatorBot_AuditLevel, configuration.TranslatorBot_AuditChannelID, message); err != nil {
		p.translatorError("write translation audit", err, "channel_id", post.ChannelId, "post_id", post.Id)
	}
}

func (p *Plugin) translatorError(operation string, err error, fields ...any) {
	p.translatorErrorWithChannel(operation, err, p.getConfiguration().TranslatorBot_ErrorChannelID, fields...)
}

func (p *Plugin) translatorErrorWithChannel(operation string, err error, channelID string, fields ...any) {
	fields = append(fields, "error", err)
	p.reporter.Error(p.API, p.translatorBot.UserId, channelID, "translator: "+operation, fields...)
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
