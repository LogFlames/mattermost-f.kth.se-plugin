import React from 'react';
import PropTypes from 'prop-types';
import Select from 'react-select';

import {createValidatedMatrixSetting} from '../../../../webapp/src/shared/components/admin_settings/matrix_setting_factory';
import {isEmojiName} from '../../../../webapp/src/shared/components/admin_settings/inputs/emoji_input/emoji_input';

const authMethods = [
    {value: 'email', label: 'Email and password'},
    {value: 'ldap', label: 'LDAP'},
    {value: 'saml', label: 'SAML'},
    {value: 'openid', label: 'OpenID Connect'},
    {value: 'gitlab', label: 'GitLab'},
    {value: 'google', label: 'Google'},
    {value: 'office365', label: 'Office 365'},
];

export function OnboardingAuthMethods({id, value, onChange, setSaveNeeded}) {
    const selected = Array.isArray(value) ? value : [];
    return (
        <Select
            isMulti={true}
            options={authMethods}
            value={authMethods.filter((option) => selected.includes(option.value))}
            onChange={(options) => {
                onChange(id, (options || []).map((option) => option.value));
                setSaveNeeded();
            }}
            placeholder='Select authentication methods'
            menuPortalTarget={document.body}
            styles={{menuPortal: (provided) => ({...provided, zIndex: 9999})}}
        />
    );
}

OnboardingAuthMethods.propTypes = {
    id: PropTypes.string.isRequired,
    value: PropTypes.arrayOf(PropTypes.string),
    onChange: PropTypes.func.isRequired,
    setSaveNeeded: PropTypes.func.isRequired,
};

export const ReactionChannels = createValidatedMatrixSetting({
    title: 'Reaction channel rules',
    fields: [
        {name: 'post_id', type: 'string', placeholder: 'Post ID'},
        {name: 'emojis', type: 'emoji', placeholder: ':emoji:', isMulti: true, withColons: true, customOnly: false},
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

