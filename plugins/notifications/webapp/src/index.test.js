import React from 'react';
import ReactDOM from 'react-dom';
import {act} from 'react-dom/test-utils';

import manifest from '../../plugin.json';
import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';

jest.mock('./selector_bot_channels', () => ({
    NotificationFreeChannels: () => <div>{'Notification-free channels'}</div>,
    MutedChannels: () => <div>{'Muted channels'}</div>,
}));

test('registers notification reporting channel settings', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledTimes(4);
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('ErrorChannelID', SelectChannel, {showTitle: true});
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('AuditChannelID', SelectChannel, {showTitle: true});
        const checkSetting = async (key, text) => {
            const registration = registry.registerAdminConsoleCustomSetting.mock.calls.find(([name]) => name === key);
            expect(registration[2]).toEqual({showTitle: false});
            const Setting = registration[1];
            const container = document.createElement('div');
            act(() => {
                ReactDOM.render(<Setting/>, container);
            });
            await act(async () => {
                await new Promise((resolve) => setTimeout(resolve, 30));
            });
            expect(container.textContent).toContain(text);
            ReactDOM.unmountComponentAtNode(container);
        };
        await checkSetting('NotificationFreeChannels', 'Notification-free channels');
        await checkSetting('MutedChannels', 'Muted channels');
    } finally {
        delete window.registerPlugin;
    }
});
