import manifest from '../../plugin.json';
import {SelectChannel, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';
import {registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

const GoogleGroupsSyncOverview = lazyComponent(() => import('./components/google_groups_sync_overview'));
const GoogleGroupsTeamRemovalStatus = lazyComponent(() => import('./components/google_groups_team_removal_status'));
const GoogleGroupAliases = lazyComponent(() => import('./components/google_group_aliases'));
const GoogleUsergroupSyncs = lazyComponent(() => import('./components/google_usergroup_syncs'));

class Plugin {
    initialize(registry) {
        registerReportingSettings(registry);
        registerSettings(registry, {
            GoogleGroupsUsergroupSyncReportChannelID: SelectChannel,
            GoogleGroupsSyncAdminUsers: SelectUsers,
            GoogleGroupsSyncOverview: [GoogleGroupsSyncOverview, {}],
            GoogleGroupsTeamRemovalStatus: [GoogleGroupsTeamRemovalStatus, {}],
            GoogleGroupsAliases: [GoogleGroupAliases, {}],
            GoogleGroupsUsergroupSyncs: [GoogleUsergroupSyncs, {}],
        });
    }
}

window.registerPlugin(manifest.id, new Plugin());
