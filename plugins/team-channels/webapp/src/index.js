import React from 'react';

import manifest from '../../plugin.json';
import {LoggingChannel, SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';

import DefaultChannelsSettings from './components/default_channels_settings';
import {registerTeamLeaveCleanup} from './team_leave_cleanup';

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
        registry.registerAdminConsoleCustomSetting('DefaultChannels_Custom', TeamDefaultChannels);
        registry.registerAdminConsoleCustomSetting('LoggingChannelID', LoggingChannel, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
