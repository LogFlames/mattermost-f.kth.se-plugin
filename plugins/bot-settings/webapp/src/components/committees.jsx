import {createValidatedMatrixSetting} from '../../../../../webapp/src/shared/components/admin_settings/matrix_setting_factory';

export const validate = (entries) => {
    if (!Array.isArray(entries)) {
        return 'Committees must be a list.';
    }
    const keys = new Set();
    const emojis = new Set();
    for (const [index, entry] of entries.entries()) {
        if (!entry || ['key', 'emoji', 'email', 'name_sv', 'name_en'].some((field) => typeof entry[field] !== 'string')) {
            return `Committee entry ${index + 1} requires a key, emoji, email, and both display names.`;
        }
        if (!entry || !(/^[a-z0-9][a-z0-9_-]*$/).test((entry.key || '').trim())) {
            return `Committee entry ${index + 1} requires a lowercase key without whitespace.`;
        }
        const emoji = (entry.emoji || '').trim().toLowerCase();
        if (!(/^[a-zA-Z0-9_+-]{1,64}$/).test(emoji)) {
            return `Committee entry ${index + 1} requires an emoji name without colons.`;
        }
        if (!(/^[^\s@<>]+@[^\s@<>]+$/).test((entry.email || '').trim())) {
            return `Committee entry ${index + 1} requires a plain email address.`;
        }
        if (!(entry.name_sv || '').trim() || !(entry.name_en || '').trim() || !Number.isSafeInteger(entry.featured_media) || entry.featured_media <= 0) {
            return `Committee entry ${index + 1} requires both display names and a positive safe-integer media ID.`;
        }
        if (keys.has(entry.key.trim()) || emojis.has(emoji)) {
            return `Committee entry ${index + 1} repeats a key or emoji.`;
        }
        for (const field of ['users', 'groups']) {
            if (typeof entry[field] !== 'undefined' && (!Array.isArray(entry[field]) || entry[field].some((id) => typeof id !== 'string' || !(/^[a-z0-9]{26}$/).test(id)))) {
                return `Committee entry ${index + 1} requires valid selected users and groups.`;
            }
        }
        keys.add(entry.key.trim());
        emojis.add(emoji);
    }
    return '';
};

export default createValidatedMatrixSetting({
    title: 'Committees',
    fields: [
        {name: 'key', type: 'string', placeholder: 'Committee key'},
        {name: 'users', type: 'users', placeholder: 'Authorized users'},
        {name: 'groups', type: 'groups', placeholder: 'Authorized groups', breakAfter: true},
        {name: 'emoji', type: 'emoji', placeholder: 'Publishing emoji', customOnly: false},
        {name: 'email', type: 'string', placeholder: 'Contact email'},
        {name: 'name_sv', type: 'string', placeholder: 'Swedish display name'},
        {name: 'name_en', type: 'string', placeholder: 'English display name'},
        {name: 'featured_media', type: 'int', placeholder: 'Featured-media ID'},
    ],
    sort: ['key'],
    validate,
});
