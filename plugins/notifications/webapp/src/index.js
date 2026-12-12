import manifest from '../../plugin.json';

import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';

import {NotificationFreeChannels, MutedChannels} from './selector_bot_channels';

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('NotificationFreeChannels', NotificationFreeChannels, {showTitle: false});
        registry.registerAdminConsoleCustomSetting('MutedChannels', MutedChannels, {showTitle: false});
    }
}

window.registerPlugin(manifest.id, new Plugin());
