import {createValidatedMatrixSetting} from '../../../../../webapp/src/shared/components/admin_settings/matrix_setting_factory';

export const validateTranslatorChannels = (entries) => {
    if (!Array.isArray(entries)) {
        return 'Configuration type error';
    }
    const channelIDs = new Set();
    for (const [index, entry] of entries.entries()) {
        if (!entry || typeof entry !== 'object') {
            return `Configuration ${index + 1} type error.`;
        }
        if (!Array.isArray(entry.channel_ids) || entry.channel_ids.length === 0) {
            return `Configuration ${index + 1} must have a channel.`;
        }
        if (!entry.name || !entry.name.trim()) {
            return `Configuration ${index + 1} must have an identifying name.`;
        }
        for (const channelID of entry.channel_ids) {
            if (typeof channelID !== 'string' || !channelID.trim()) {
                return `Configuration ${index + 1} has an empty channel.`;
            }
            if (channelIDs.has(channelID)) {
                return `Configuration ${index + 1} duplicates a channel that is already configured.`;
            }
            channelIDs.add(channelID);
        }
        if (entry.delivery !== 'reply' && entry.delivery !== 'dm') {
            return `Configuration ${index + 1} delivery must be reply or dm.`;
        }
        if (entry.delivery === 'dm' && (!entry.direct_message_prefix || !entry.direct_message_prefix.trim())) {
            return `Configuration ${index + 1} needs a direct-message prefix.`;
        }
    }
    return '';
};

export default createValidatedMatrixSetting({
    title: 'Translator channels',
    fields: [
        {name: 'name', label: 'Name', type: 'string', className: 'col-xs-12 col-sm-3'},
        {name: 'channel_ids', label: 'Monitored channels', type: 'channels', className: 'col-xs-12 col-sm-4'},
        {name: 'delivery', label: 'reply|dm', type: 'string', className: 'col-xs-12 col-sm-2'},
        {name: 'add_to_channel_ids', label: 'Add author to', type: 'channels', className: 'col-xs-12 col-sm-4'},
        {name: 'mute_added_channels', label: 'Mute auto-added channels', type: 'boolean'},
        {name: 'direct_message_prefix', label: 'DM prefix', type: 'string', className: 'col-xs-12 col-sm-6'},
        {name: 'model-override', label: 'Mistral model override', type: 'string', className: 'col-xs-12 col-sm-4'},
    ],
    validate: validateTranslatorChannels,
});
