import manifest from '../../plugin.json';

import createSelectSetting from '../../../../webapp/src/shared/components/admin_settings/select_setting_factory';
import {createValidatedMatrixSetting} from '../../../../webapp/src/shared/components/admin_settings/matrix_setting_factory';
import {SelectChannel, SelectChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import {isEmojiName} from '../../../../webapp/src/shared/components/admin_settings/inputs/strings_input';

const JoinLeaveFreeBotUser = createSelectSetting({
    type: 'users',
    placeholder: 'Select bot user id',
});

const ReactionChannels = createValidatedMatrixSetting({
    title: 'Reaction channel rules',
    fields: [
        {name: 'post_id', type: 'string', placeholder: 'Post ID'},
        {name: 'emojis', type: 'strings', placeholder: 'Emoji names (e.g. :wave:)', isValidValue: isEmojiName},
        {name: 'channel_ids', type: 'channels', placeholder: 'Destination channels'},
    ],
    validate: (entries) => {
        for (const [index, entry] of entries.entries()) {
            const emojis = entry?.emojis;
            if (!entry?.post_id?.trim() || !Array.isArray(emojis) || !emojis.length || emojis.some((emoji) => !isEmojiName(emoji)) || !Array.isArray(entry.channel_ids) || !entry.channel_ids.length || entry.channel_ids.some((id) => !id || !id.trim())) {
                return `Rule ${index + 1} needs a post ID, emoji names in :name: format and at least one channel.`;
            }
        }
        return '';
    },
});

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ModeratorBot_Channels', SelectChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('JoinLeaveFree_BotUserId', JoinLeaveFreeBotUser, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ReactionChannels', ReactionChannels, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
