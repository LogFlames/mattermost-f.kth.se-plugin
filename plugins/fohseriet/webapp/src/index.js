import manifest from '../../plugin.json';
import {SelectChannel, SelectTeams, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import {isEmojiName} from '../../../../webapp/src/shared/components/admin_settings/inputs/strings_input';
import {createValidatedMatrixSetting} from '../../../../webapp/src/shared/components/admin_settings/matrix_setting_factory';

const EmojiRules = createValidatedMatrixSetting({
    title: 'Emoji rules',
    fields: [
        {name: 'emojis', type: 'strings', placeholder: 'Protected emoji names (e.g. :fohserietserdig:)', isValidValue: isEmojiName},
        {name: 'replacement', type: 'string', placeholder: 'Replacement (e.g. :eyes:)'},
    ],
    validate: (entries) => {
        const seen = new Set();
        for (const [index, entry] of entries.entries()) {
            if (!Array.isArray(entry?.emojis) || !entry.emojis.length || entry.emojis.some((emoji) => !isEmojiName(emoji)) || !isEmojiName(entry?.replacement)) {
                return `Rule ${index + 1} needs protected emoji and a replacement in :name: format.`;
            }
            for (const emoji of entry.emojis) {
                if (emoji === entry.replacement) {
                    return `Rule ${index + 1} cannot replace an emoji with itself.`;
                }
                if (seen.has(emoji)) {
                    return `Protected emoji ${emoji} appears more than once.`;
                }
                seen.add(emoji);
            }
        }
        for (const [index, entry] of entries.entries()) {
            if (seen.has(entry.replacement)) {
                return `Rule ${index + 1} cannot use a protected emoji as its replacement.`;
            }
        }
        return '';
    },
});

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('Fohsare', SelectUsers, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('Teams', SelectTeams, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('EmojiRules', EmojiRules, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
