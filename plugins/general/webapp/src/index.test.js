import React, {act} from 'react';
import {render, unmount} from 'test_utils/react_dom';
import {fireEvent} from '@testing-library/dom';
import mockPropTypes from 'prop-types';
import Select from 'react-select';
import AsyncCreatableSelect from 'react-select/async-creatable';

import manifest from '../../plugin.json';

import {OnboardingAuthMethods} from './settings';

jest.mock('react-redux', () => ({
    connect: () => (Component) => (props) => (
        <Component
            {...props}
            actions={{
                getChannel: async (id) => ({data: {id, team_id: 'team'}}),
                getTeams: async () => ({data: []}),
                getCustomEmojiByName: async () => ({error: {status_code: 404}}),
                getCustomEmojis: async () => ({data: []}),
                searchCustomEmojis: async () => ({data: []}),
            }}
        />
    ),
}));

jest.mock('../../../../webapp/src/shared/components/admin_settings/inputs/channels_input', () => {
    const MockChannels = ({onChange}) => (
        <button onClick={() => onChange([{id: 'channel-one'}, {id: 'channel-two'}])}>
            {'Select channels'}
        </button>
    );
    MockChannels.propTypes = {onChange: mockPropTypes.func.isRequired};
    return MockChannels;
});

jest.mock('react-select/async-creatable', () => {
    const MockStrings = jest.fn(({onChange}) => (
        <button onClick={() => onChange([{name: 'wave'}, {name: 'heart'}])}>
            {'Select emoji names'}
        </button>
    ));
    MockStrings.propTypes = {onChange: mockPropTypes.func.isRequired};
    return MockStrings;
});

jest.mock('react-select', () => {
    const MockSelect = jest.fn(({onChange}) => (
        <button onClick={() => onChange([{value: 'email'}, {value: 'openid'}])}>
            {'Select authentication methods'}
        </button>
    ));
    MockSelect.propTypes = {onChange: mockPropTypes.func.isRequired};
    return MockSelect;
});

const isAddButton = (button) => button.textContent === 'Add Entry';

test('selects and serializes onboarding authentication methods', () => {
    const onChange = jest.fn();
    const setSaveNeeded = jest.fn();
    const container = document.createElement('div');
    document.body.appendChild(container);
    try {
        act(() => render(
            <OnboardingAuthMethods
                id='OnboardingAuthMethods'
                value={['saml']}
                onChange={onChange}
                setSaveNeeded={setSaveNeeded}
            />,
            container,
        ));
        const props = Select.mock.calls[Select.mock.calls.length - 1][0];
        expect(props.isMulti).toBe(true);
        expect(props.value.map(({value}) => value)).toEqual(['saml']);
        expect(props.options.map(({value}) => value)).toEqual(['email', 'ldap', 'saml', 'openid', 'gitlab', 'google', 'office365']);
        act(() => fireEvent.click(container.querySelector('button')));
        expect(onChange).toHaveBeenCalledWith('OnboardingAuthMethods', ['email', 'openid']);
        expect(setSaveNeeded).toHaveBeenCalled();
    } finally {
        unmount(container);
        container.remove();
    }
});

test('registers General settings under their plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {
            registerAdminConsoleCustomSetting: jest.fn(),
            registerWebSocketEventHandler: jest.fn(),
            registerReconnectHandler: jest.fn(),
        };
        const store = {getState: () => ({entities: {users: {currentUserId: ''}}}), subscribe: () => jest.fn()};
        const plugin = registerPlugin.mock.calls[0][1];
        plugin.initialize(registry, store);
        expect(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key]) => key)).toEqual([
            'ErrorChannelID',
            'AuditChannelID',
            'OnboardingAuthMethods',
            'OnboardingDefaultTeams',
            'ModeratorBot_Channels',
            'ReactionChannels',
        ]);
        expect(registry.registerWebSocketEventHandler).toHaveBeenCalledWith('leave_team', expect.any(Function));

        const Setting = registry.registerAdminConsoleCustomSetting.mock.calls.find(([key]) => key === 'ReactionChannels')[1];
        const onChange = jest.fn();
        const container = document.createElement('div');
        document.body.appendChild(container);
        try {
            act(() => {
                render(
                    <Setting
                        id='ReactionChannels'
                        value={[]}
                        onChange={onChange}
                        setSaveNeeded={jest.fn()}
                    />,
                    container,
                );
            });
            const deadline = Date.now() + 2000;
            const waitForEntry = async () => {
                if (container.querySelector('a')) {
                    return;
                }
                if (Date.now() >= deadline) {
                    throw new Error(`Reaction channel settings did not load: ${container.textContent}`);
                }
                await act(async () => {
                    await new Promise((resolve) => setTimeout(resolve, 20));
                });
                await waitForEntry();
            };
            await waitForEntry();
            expect(container.textContent).toContain('+ Add Entry');
            await act(async () => {
                fireEvent.click(container.querySelector('a'));
            });
            const selector = AsyncCreatableSelect.mock.calls[AsyncCreatableSelect.mock.calls.length - 1][0];
            expect(selector.isValidNewOption(':wave:')).toBe(true);
            expect(selector.isValidNewOption('wave')).toBe(true);
            for (const invalid of [':wave', 'wave:', '::', ':two words:', ':two:parts:']) {
                expect(selector.isValidNewOption(invalid)).toBe(false);
            }
            const input = container.querySelector('input');
            await act(async () => {
                fireEvent.change(input, {target: {value: 'post-id'}});
            });
            await act(async () => {
                fireEvent.click(container.querySelectorAll('button')[0]);
            });
            await act(async () => {
                fireEvent.click(container.querySelectorAll('button')[1]);
            });
            await act(async () => {
                const add = [...container.querySelectorAll('button')].find(isAddButton);
                fireEvent.click(add);
            });
            expect(onChange).toHaveBeenLastCalledWith('ReactionChannels', [{
                post_id: 'post-id',
                emojis: [':wave:', ':heart:'],
                channel_ids: ['channel-one', 'channel-two'],
            }]);
        } finally {
            unmount(container);
            container.remove();
            plugin.uninitialize();
        }
    } finally {
        delete window.registerPlugin;
    }
});
