import manifest from '../../plugin.json';

test('registers digest configuration controls', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key]) => key).sort()).toEqual([
            'AuditChannelID',
            'CurrentChannel',
            'DailyEN',
            'DailySV',
            'ErrorChannelID',
            'Model',
            'SourceChannelsEN',
            'SourceChannelsSV',
            'WeeklyEN',
            'WeeklySV',
        ]);
    } finally {
        delete window.registerPlugin;
    }
});
