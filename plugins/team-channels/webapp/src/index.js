import React from 'react';

import manifest from '../../plugin.json';
import {SelectChannel, SelectTeams} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

import {registerTeamLeaveCleanup} from './team_leave_cleanup';

const DefaultChannelsSettings = lazyComponent(() => import('./components/default_channels_settings'));

const TeamDefaultChannels = (props) => (
    <DefaultChannelsSettings
        {...props}
        pluginId={manifest.id}
    />
);

class Plugin {
    initialize(registry, store) {
        registerTeamLeaveCleanup(registry, store);
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('DefaultChannels_JoinLeaveFreeTeams', SelectTeams, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('DefaultChannels_Custom', TeamDefaultChannels);
    }
}

window.registerPlugin(manifest.id, new Plugin());
