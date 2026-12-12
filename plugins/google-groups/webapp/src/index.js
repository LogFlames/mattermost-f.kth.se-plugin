import manifest from '../../plugin.json';
import {SelectChannel, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

const GoogleGroupsSyncOverview = lazyComponent(() => import('./components/google_groups_sync_overview'));
const GoogleGroupAliases = lazyComponent(() => import('./components/google_group_aliases'));
const GoogleUsergroupSyncs = lazyComponent(() => import('./components/google_usergroup_syncs'));

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('GoogleGroupsUsergroupSyncReportChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('GoogleGroupsSyncAdminUsers', SelectUsers, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('GoogleGroupsSyncOverview', GoogleGroupsSyncOverview);
        registry.registerAdminConsoleCustomSetting('GoogleGroupsAliases', GoogleGroupAliases);
        registry.registerAdminConsoleCustomSetting('GoogleGroupsUsergroupSyncs', GoogleUsergroupSyncs);
    }
}

window.registerPlugin(manifest.id, new Plugin());
