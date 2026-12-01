import manifest from '../../plugin.json';

test('registers Google Groups settings under the Google Groups plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key]) => key)).toEqual([
            'ErrorChannelID',
            'AuditChannelID',
            'GoogleGroupsSyncAdminUsers',
            'GoogleGroupsSyncOverview',
            'GoogleGroupsAliases',
            'GoogleGroupsUsergroupSyncs',
        ]);
    } finally {
        delete window.registerPlugin;
    }
});
