import manifest from '../../plugin.json';
import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';

test('registers Google Groups settings under the Google Groups plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        const registrations = registry.registerAdminConsoleCustomSetting.mock.calls;
        expect(registrations.map(([key]) => key)).toEqual([
            'ErrorChannelID',
            'AuditChannelID',
            'GoogleGroupsUsergroupSyncReportChannelID',
            'GoogleGroupsSyncAdminUsers',
            'GoogleGroupsSyncOverview',
            'GoogleGroupsTeamRemovalStatus',
            'GoogleGroupsAliases',
            'GoogleGroupsUsergroupSyncs',
        ]);
        expect(registrations).toContainEqual([
            'GoogleGroupsUsergroupSyncReportChannelID',
            SelectChannel,
            {showTitle: true},
        ]);
    } finally {
        delete window.registerPlugin;
    }
});
