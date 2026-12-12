import React from 'react';
import ReactDOM from 'react-dom';
import {act, Simulate} from 'react-dom/test-utils';
import mockPropTypes from 'prop-types';
import CreatableSelect from 'react-select/creatable';

import manifest from '../../plugin.json';
import {SelectChannel, SelectTeams, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';

jest.mock('react-redux', () => ({
    connect: () => (Component) => (props) => (
        <Component
            {...props}
            actions={{}}
        />
    ),
}));

jest.mock('react-select/creatable', () => {
    const MockStrings = jest.fn(({onChange}) => (
        <button onClick={() => onChange([{value: ':wave:'}, {value: ':heart:'}])}>{'Select emoji'}</button>
    ));
    MockStrings.propTypes = {onChange: mockPropTypes.func.isRequired};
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
                ReactDOM.render(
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
                Simulate.click(container.querySelector('a'));
            });
            const selector = CreatableSelect.mock.calls[CreatableSelect.mock.calls.length - 1][0];
            expect(selector.isValidNewOption(':wave:')).toBe(true);
            expect(selector.isValidNewOption('wave')).toBe(false);
            await act(async () => {
                Simulate.click(container.querySelector('button'));
            });
            await act(async () => {
                Simulate.change(container.querySelector('input'), {target: {value: ':eyes:'}});
            });
            await act(async () => {
                Simulate.click([...container.querySelectorAll('button')].find(isAddButton));
            });
            expect(onChange).toHaveBeenLastCalledWith('EmojiRules', [{emojis: [':wave:', ':heart:'], replacement: ':eyes:'}]);
            expect(setSaveNeeded).toHaveBeenCalled();
            await act(async () => {
                ReactDOM.render(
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
                ReactDOM.render(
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
            ReactDOM.unmountComponentAtNode(container);
            container.remove();
        }
    } finally {
        delete window.registerPlugin;
    }
});
