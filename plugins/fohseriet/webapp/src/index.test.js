import React, {act} from 'react';
import {render, unmount} from 'test_utils/react_dom';
import {fireEvent} from '@testing-library/dom';
import mockPropTypes from 'prop-types';
import AsyncCreatableSelect from 'react-select/async-creatable';

import manifest from '../../plugin.json';
import {SelectChannel, SelectTeams, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';

jest.mock('react-redux', () => ({
    connect: () => (Component) => (props) => (
        <Component
            {...props}
            actions={{
                getCustomEmojiByName: async (name) => ({data: {id: `emoji-${name}`, name}}),
                getCustomEmojis: async () => ({data: []}),
                searchCustomEmojis: async () => ({data: []}),
            }}
        />
    ),
}));

jest.mock('react-select/async-creatable', () => {
    const MockStrings = jest.fn(({onChange, isMulti}) => (
        <button onClick={() => onChange(isMulti ? [{name: 'wave'}, {name: 'heart'}] : {name: 'eyes'})}>{'Select emoji'}</button>
    ));
    MockStrings.propTypes = {onChange: mockPropTypes.func.isRequired, isMulti: mockPropTypes.bool};
    return MockStrings;
});

const isAddButton = (button) => button.textContent === 'Add Entry';

test('registers Föhseriet settings', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledTimes(5);
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('ErrorChannelID', SelectChannel, {showTitle: true});
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('AuditChannelID', SelectChannel, {showTitle: true});
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('Fohsare', SelectUsers, {showTitle: true});
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('Teams', SelectTeams, {showTitle: true});
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('EmojiRules', expect.any(Function), {showTitle: true});
        const Setting = registry.registerAdminConsoleCustomSetting.mock.calls.find(([key]) => key === 'EmojiRules')[1];
        const onChange = jest.fn();
        const setSaveNeeded = jest.fn();
        const container = document.createElement('div');
        document.body.appendChild(container);
        try {
            act(() => {
                render(
                    <Setting
                        id='EmojiRules'
                        value={[]}
                        onChange={onChange}
                        setSaveNeeded={setSaveNeeded}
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
                    throw new Error(`Emoji settings did not load: ${container.textContent}`);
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
            const selector = AsyncCreatableSelect.mock.calls.find(([props]) => props.isMulti)[0];
            expect(selector.isValidNewOption(':wave:')).toBe(true);
            expect(selector.isValidNewOption('wave')).toBe(true);
            await act(async () => {
                fireEvent.click(container.querySelector('button'));
            });
            await act(async () => {
                fireEvent.click(container.querySelectorAll('button')[1]);
            });
            await act(async () => {
                fireEvent.click([...container.querySelectorAll('button')].find(isAddButton));
            });
            expect(onChange).toHaveBeenLastCalledWith('EmojiRules', [{emojis: [':wave:', ':heart:'], replacement: ':eyes:'}]);
            expect(setSaveNeeded).toHaveBeenCalled();
            await act(async () => {
                render(
                    <Setting
                        id='EmojiRules'
                        value={[{emojis: [':wave:'], replacement: ':wave:'}]}
                        onChange={onChange}
                        setSaveNeeded={setSaveNeeded}
                    />,
                    container,
                );
            });
            expect(container.querySelector('[role="alert"]').textContent).toContain('cannot replace an emoji with itself');
            await act(async () => {
                render(
                    <Setting
                        id='EmojiRules'
                        value={[
                            {emojis: [':wave:'], replacement: ':heart:'},
                            {emojis: [':heart:'], replacement: ':eyes:'},
                        ]}
                        onChange={onChange}
                        setSaveNeeded={setSaveNeeded}
                    />,
                    container,
                );
            });
            expect(container.querySelector('[role="alert"]').textContent).toContain('cannot use a protected emoji');
        } finally {
            unmount(container);
            container.remove();
        }
    } finally {
        delete window.registerPlugin;
    }
});
