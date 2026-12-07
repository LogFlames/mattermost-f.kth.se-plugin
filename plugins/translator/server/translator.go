package main

import (
	"fmt"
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
			if _, err := p.API.AddUserToChannel(addToChannelID, post.UserId, p.translatorBot.UserId); err != nil {
				p.translatorError("add message author to configured channel", err, "channel_id", addToChannelID, "user_id", post.UserId)
			}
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
	model := modelOverride
	if model == "" {
		model = configuration.TranslatorBot_MistralModel.ID
	}
	client := mistral.NewClient(configuration.TranslatorBot_APIKey, model)
	client.LogError = func(message string, fields ...any) { p.API.LogError(message, fields...) }
	if model == configuration.TranslatorBot_MistralModel.ID && configuration.TranslatorBot_MistralModel.ReasoningEffort != "" {
		client.ReasoningEffort = configuration.TranslatorBot_MistralModel.ReasoningEffort
	}
	return client.Complete(
		configuration.TranslatorBot_SystemPrompt+"\n"+configuration.TranslatorBot_Dictionary,
		userPrompt,
	)
}

func (p *Plugin) notifyTranslationFailure(userID string, post *model.Post, delivery string) {
	message := "The translation of post [" + post.Id + "](https://mattermost.fysiksektionen.se/fysiksektionen/pl/" + post.Id + ") could not be produced. Please contact the Mattermost administrators for assistance."

	switch delivery {
	case "reply":
		if p.API.SendEphemeralPost(userID, &model.Post{
			UserId: p.translatorBot.UserId, ChannelId: post.ChannelId, RootId: post.Id, Message: message,
		}) == nil {
			p.translatorError("notify user of translation failure", fmt.Errorf("send ephemeral reply failed"), "user_id", userID, "post_id", post.Id)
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
			p.translatorError("notify user of translation failure", fmt.Errorf("send ephemeral direct message failed"), "user_id", userID, "post_id", post.Id)
		}
	default:
		p.translatorError("notify user of translation failure", fmt.Errorf("unsupported delivery mode %q", delivery), "user_id", userID, "post_id", post.Id)
	}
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
	if !reporting.AuditLevelEnabled(configuration.TranslatorBot_AuditLevel) || configuration.TranslatorBot_AuditChannelID == "" {
		return
	}
	if _, err := p.API.CreatePost(&model.Post{
		UserId: p.translatorBot.UserId, ChannelId: configuration.TranslatorBot_AuditChannelID,
		Message: fmt.Sprintf("Translated post `%s` in channel `%s`.", post.Id, post.ChannelId),
	}); err != nil {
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
