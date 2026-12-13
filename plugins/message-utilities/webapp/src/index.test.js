import React, {act} from 'react';
import {render, unmount} from 'test_utils/react_dom';
import {fireEvent} from '@testing-library/dom';
import mockPropTypes from 'prop-types';
import CreatableSelect from 'react-select/creatable';

import manifest from '../../plugin.json';

jest.mock('react-redux', () => ({
    connect: () => (Component) => (props) => (
        <Component
            {...props}
            actions={{
                getChannel: async (id) => ({data: {id, team_id: 'team'}}),
                getTeams: async () => ({data: []}),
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

jest.mock('react-select/creatable', () => {
    const MockStrings = jest.fn(({onChange}) => (
        <button onClick={() => onChange([{value: ':wave:'}, {value: ':heart:'}])}>
            {'Select emoji names'}
        </button>
    ));
    MockStrings.propTypes = {onChange: mockPropTypes.func.isRequired};
    return MockStrings;
});

const isAddButton = (button) => button.textContent === 'Add Entry';

test('registers message utility settings under their plugin', async () => {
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
            'ModeratorBot_Channels',
            'ReactionChannels',
        ]);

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
            const selector = CreatableSelect.mock.calls[CreatableSelect.mock.calls.length - 1][0];
            expect(selector.isValidNewOption(':wave:')).toBe(true);
            for (const invalid of ['wave', ':wave', 'wave:', '::', ':two words:', ':two:parts:']) {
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
