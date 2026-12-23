import React, {act} from 'react';
import {fireEvent} from '@testing-library/dom';
import AsyncCreatableSelect from 'react-select/async-creatable';
import {render, unmount} from 'test_utils/react_dom';

import manifest from '../../plugin.json';
import {SelectChannel, SelectUser, SelectUsers, SelectGroups} from '../../../../webapp/src/shared/components/admin_settings/selectors';

import Channels, {validate as validateChannels} from './components/channels';
import Committees, {validate as validateCommittees} from './components/committees';

jest.mock('react-redux', () => ({
    connect: () => (Component) => {
        const actions = {
            getChannel: async (id) => ({data: {id, team_id: 'team', display_name: 'Channel'}}),
            getTeams: async () => ({data: []}),
            getProfilesByIds: async (ids) => ({data: ids.map((id) => ({id, username: 'user'}))}),
            getGroup: async (id) => ({data: {id, display_name: 'Group'}}),
            searchChannels: jest.fn(),
            searchProfiles: jest.fn(),
            searchGroups: jest.fn(),
            getCustomEmojiByName: async (name) => ({data: {id: 'emoji-id', name}}),
            getCustomEmojis: jest.fn(),
            searchCustomEmojis: jest.fn(),
        };
        return (props) => (
            <Component
                {...props}
                actions={actions}
            />
        );
    },
}));
jest.mock('react-select/async', () => jest.fn(() => null));
jest.mock('react-select/async-creatable', () => jest.fn(() => null));

const channel = {channel_id: 'a'.repeat(26), language: 'sv'};
const committee = {
    key: 'committee',
    emoji: 'publish-committee',
    email: 'committee@example.org',
    name_sv: 'Committee SV',
    name_en: 'Committee EN',
    featured_media: 42,
    users: ['b'.repeat(26)],
    groups: ['c'.repeat(26)],
};

test('registers empty-default bot settings', async () => {
    window.registerPlugin = jest.fn();
    try {
        await import('./index');
        expect(window.registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        window.registerPlugin.mock.calls[0][1].initialize(registry);
        const registered = Object.fromEntries(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key, Component]) => [key, Component]));
        expect(Object.keys(registered)).toEqual([
            'ErrorChannelID', 'WebsitePublisherBotID', 'WebsitePublisherChannels',
            'WebsitePublisherCommittees', 'WebsitePublisherGlobalUsers', 'WebsitePublisherGlobalGroups',
        ]);
        expect(registered).toMatchObject({
            ErrorChannelID: SelectChannel,
            WebsitePublisherBotID: SelectUser,
            WebsitePublisherGlobalUsers: SelectUsers,
            WebsitePublisherGlobalGroups: SelectGroups,
        });
        const settings = manifest.settings_schema.sections.flatMap((section) => section.settings);
        expect(settings.every((setting) => !Object.hasOwn(setting, 'default') || (Array.isArray(setting.default) && setting.default.length === 0))).toBe(true);
    } finally {
        delete window.registerPlugin;
    }
});

test.each([
    {key: 'WebsitePublisherChannels', Setting: Channels, row: channel, label: 'sv|en', field: 'language', nextValue: 'en'},
    {key: 'WebsitePublisherCommittees', Setting: Committees, row: committee, label: 'English display name', field: 'name_en', nextValue: 'updated'},
])('$key preserves all fields on edits', async ({key, Setting, row, label, field, nextValue}) => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const onChange = jest.fn();
    const setSaveNeeded = jest.fn();
    try {
        await act(async () => render(
            <Setting
                id={key}
                value={[row]}
                onChange={onChange}
                setSaveNeeded={setSaveNeeded}
            />,
            container,
        ));
        const input = container.querySelector(`input[aria-label="${label}"]`);
        expect(input).not.toBeNull();
        if (key === 'WebsitePublisherCommittees') {
            const lines = container.querySelectorAll('div.row');
            expect(lines).toHaveLength(2);
            expect([...lines[0].children].map((cell) => cell.querySelector('input')?.getAttribute('aria-label') || cell.querySelector('[aria-hidden="true"]')?.textContent)).toEqual([
                'Committee key', 'Authorized users', 'Authorized groups',
            ]);
            expect([...lines[1].querySelectorAll('input')].map((element) => element.getAttribute('aria-label'))).toEqual([
                'Contact email', 'Swedish display name', 'English display name', 'Featured-media ID',
            ]);
            expect(lines[1].firstElementChild.querySelector('[aria-hidden="true"]').textContent).toBe('Publishing emoji');
        } else {
            expect([...container.querySelectorAll('input')].map((element) => element.getAttribute('aria-label'))).toEqual(['sv|en']);
        }
        await act(async () => fireEvent.change(input, {target: {value: nextValue}}));
        expect(onChange).toHaveBeenLastCalledWith(key, [{...row, [field]: nextValue}]);
        expect(setSaveNeeded).toHaveBeenCalled();
    } finally {
        unmount(container);
        container.remove();
    }
});

test('selects a publishing emoji by name without changing committee permissions or metadata', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const onChange = jest.fn();
    try {
        await act(async () => render(
            <Committees
                id='WebsitePublisherCommittees'
                value={[committee]}
                onChange={onChange}
                setSaveNeeded={jest.fn()}
            />,
            container,
        ));
        const selector = AsyncCreatableSelect.mock.calls.filter(([props]) => props.placeholder === 'Publishing emoji').pop()[0];
        expect(selector.isMulti).toBe(false);
        expect(selector.value.name).toBe(committee.emoji);
        await act(async () => selector.onChange({id: 'different-emoji-id', name: 'publish-next'}));
        expect(onChange).toHaveBeenLastCalledWith('WebsitePublisherCommittees', [{...committee, emoji: 'publish-next'}]);
        const systemEmoji = selector.getNewOptionData('eyes', selector.formatCreateLabel('eyes'));
        await act(async () => selector.onChange(systemEmoji));
        expect(onChange).toHaveBeenLastCalledWith('WebsitePublisherCommittees', [{...committee, emoji: 'eyes'}]);
    } finally {
        unmount(container);
        container.remove();
    }
});

test('validates empty settings, required fields, uniqueness, languages and media IDs', () => {
    expect(validateChannels([])).toBe('');
    expect(validateCommittees([])).toBe('');
    expect(validateChannels([channel])).toBe('');
    expect(validateCommittees([committee])).toBe('');
    expect(validateCommittees([{...committee, emoji: 'eyes'}])).toBe('');
    expect(validateChannels([{...channel, language: 'fr'}])).toContain('sv or en');
    expect(validateChannels([channel, {...channel, language: 'en'}])).toContain('repeats');
    expect(validateChannels([channel, {...channel, channel_id: 'd'.repeat(26)}])).toBe('');
    expect(validateChannels([{...channel, channel_id: null}])).toContain('requires');
    expect(validateCommittees([{...committee, featured_media: 1.5}])).toContain('safe-integer');
    expect(validateCommittees([{...committee, name_en: ''}])).toContain('display names');
    expect(validateCommittees([{...committee, email: 'Display <test@example.org>'}])).toContain('email');
    expect(validateCommittees([{...committee, emoji: ':publish:'}])).toContain('without colons');
    expect(validateCommittees([committee, {...committee, key: 'other'}])).toContain('repeats');
    expect(validateCommittees([committee, {...committee, key: 'other', emoji: committee.emoji.toUpperCase()}])).toContain('repeats');
    expect(validateCommittees([{...committee, groups: ['invalid']}])).toContain('selected users and groups');
});
