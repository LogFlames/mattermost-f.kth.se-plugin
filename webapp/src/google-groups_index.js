import manifest from '../../plugins/google-groups/plugin.json';

import GoogleGroupsSyncOverview from './components/admin_settings/google_groups_sync_overview';
import GoogleUsergroupSyncs from './components/admin_settings/google_usergroup_syncs';
import SelectUsers from './components/admin_settings/single_type_input/select_users';
import SelectChannel from './components/admin_settings/single_type_input/select_channel';

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('GoogleGroupsSyncAdminUsers', SelectUsers, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('GoogleGroupsSyncOverview', GoogleGroupsSyncOverview);
        registry.registerAdminConsoleCustomSetting('GoogleGroupsUsergroupSyncs', GoogleUsergroupSyncs);
    }
}

window.registerPlugin(manifest.id, new Plugin());
