import React from 'react';

import manifest from '../../plugins/team-channels/plugin.json';

import DefaultChannelsSettings from './components/admin_settings/default_channels/default_channels_cs';
import LoggingChannelId from './components/admin_settings/single_type_input/logging_channel_id';
import SelectChannel from './components/admin_settings/single_type_input/select_channel';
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
        registry.registerAdminConsoleCustomSetting('LoggingChannelID', LoggingChannelId, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
