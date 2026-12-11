import manifest from '../../plugin.json';

import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';

import NotificationFreeChannels from './notification_free_channels';

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('NotificationFreeChannels', NotificationFreeChannels, {showTitle: false});
    }
}

window.registerPlugin(manifest.id, new Plugin());
