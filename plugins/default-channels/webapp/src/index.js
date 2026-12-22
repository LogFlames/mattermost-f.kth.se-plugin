import React from 'react';

import manifest from '../../plugin.json';
import {SelectTeams} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';
import {registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

const DefaultChannelsSettings = lazyComponent(() => import('./components/default_channels_settings'));

const TeamDefaultChannels = (props) => (
    <DefaultChannelsSettings
        {...props}
        pluginId={manifest.id}
    />
);

class Plugin {
    initialize(registry) {
        registerReportingSettings(registry);
        registerSettings(registry, {
            DefaultChannels_JoinLeaveFreeTeams: SelectTeams,
            DefaultChannels_Custom: [TeamDefaultChannels, {}],
        });
    }
}

window.registerPlugin(manifest.id, new Plugin());
