import {createValidatedMatrixSetting} from '../../../../../webapp/src/shared/components/admin_settings/matrix_setting_factory';

export const validate = (entries) => {
    if (!Array.isArray(entries)) {
        return 'Channels must be a list.';
    }
    const ids = new Set();
    for (const [index, entry] of entries.entries()) {
        if (!entry || ['channel_id', 'language'].some((field) => typeof entry[field] !== 'string')) {
            return `Channel entry ${index + 1} requires a channel and language.`;
        }
        if (!(/^[a-z0-9]{26}$/).test(entry.channel_id)) {
            return `Channel entry ${index + 1} requires a valid channel ID.`;
        }
        if (!['sv', 'en'].includes((entry.language || '').trim())) {
            return `Channel entry ${index + 1} requires language sv or en.`;
        }
        if (ids.has(entry.channel_id)) {
            return `Channel entry ${index + 1} repeats a channel ID.`;
        }
        ids.add(entry.channel_id);
    }
    return '';
};

export default createValidatedMatrixSetting({
    title: 'Postable channels',
    fields: [
        {name: 'channel_id', type: 'channel', placeholder: 'Channel'},
        {name: 'language', type: 'string', placeholder: 'sv|en'},
    ],
    sort: ['channel_id'],
    validate,
});
