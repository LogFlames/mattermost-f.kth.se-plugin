import manifest from '../../plugins/google-groups/plugin.json';

test('registers Google Groups settings under the Google Groups plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./google-groups_index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key]) => key)).toEqual([
            'ErrorChannelID',
            'AuditChannelID',
            'GoogleGroupsSyncAdminUsers',
            'GoogleGroupsSyncOverview',
            'GoogleGroupsUsergroupSyncs',
        ]);
    } finally {
        delete window.registerPlugin;
    }
});
