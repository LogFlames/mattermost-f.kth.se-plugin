import manifest from '../../plugin.json';

import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';

import {NotificationFreeChannels, MutedChannels} from './selector_bot_channels';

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
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('NotificationFreeChannels', NotificationFreeChannels, {showTitle: false});
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('MutedChannels', MutedChannels, {showTitle: false});
    } finally {
        delete window.registerPlugin;
    }
});
