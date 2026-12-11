import manifest from '../../plugin.json';
import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';

test('registers notification reporting channel settings', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledTimes(2);
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('ErrorChannelID', SelectChannel, {showTitle: true});
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('AuditChannelID', SelectChannel, {showTitle: true});
    } finally {
        delete window.registerPlugin;
    }
});
