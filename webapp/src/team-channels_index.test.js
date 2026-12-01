import manifest from '../../plugins/team-channels/plugin.json';

test('registers team and channel settings and cleanup under its plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./team-channels_index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn(), registerWebSocketEventHandler: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry, {});
        expect(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key]) => key)).toEqual([
            'ErrorChannelID',
            'AuditChannelID',
            'DefaultChannels_Custom',
            'LoggingChannelID',
        ]);
        const setting = registry.registerAdminConsoleCustomSetting.mock.calls[2][1]({
            id: 'defaults', config: {}, onChange: jest.fn(), registerSaveAction: jest.fn(), unRegisterSaveAction: jest.fn(),
        });
        expect(setting.props.pluginId).toBe(manifest.id);
        expect(registry.registerWebSocketEventHandler).toHaveBeenCalledWith('leave_team', expect.any(Function));
    } finally {
        delete window.registerPlugin;
    }
});
