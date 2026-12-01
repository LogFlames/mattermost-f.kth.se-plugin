import manifest from '../../plugin.json';
import {SelectChannel, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';

import GoogleGroupsSyncOverview from './components/google_groups_sync_overview';
import GoogleGroupAliases from './components/google_group_aliases';
import GoogleUsergroupSyncs from './components/google_usergroup_syncs';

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
