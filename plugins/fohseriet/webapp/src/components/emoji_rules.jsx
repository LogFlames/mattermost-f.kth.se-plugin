import {isEmojiName} from '../../../../../webapp/src/shared/components/admin_settings/inputs/emoji_input/emoji_input';
import {createValidatedMatrixSetting} from '../../../../../webapp/src/shared/components/admin_settings/matrix_setting_factory';

const EmojiRules = createValidatedMatrixSetting({
    title: 'Emoji rules',
    fields: [
        {name: 'emojis', type: 'emoji', placeholder: ':emoji:', isMulti: true, withColons: true, customOnly: false},
        {name: 'replacement', type: 'emoji', placeholder: 'Replacement (e.g. :eyes:)', withColons: true, customOnly: false},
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

export default EmojiRules;
