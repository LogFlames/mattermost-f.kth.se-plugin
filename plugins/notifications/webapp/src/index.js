import manifest from '../../plugin.json';

import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

const NotificationFreeChannels = lazyComponent(
    () => import('./selector_bot_channels').then(({NotificationFreeChannels: Component}) => ({default: Component})),
);
const MutedChannels = lazyComponent(
    () => import('./selector_bot_channels').then(({MutedChannels: Component}) => ({default: Component})),
);

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('NotificationFreeChannels', NotificationFreeChannels, {showTitle: false});
        registry.registerAdminConsoleCustomSetting('MutedChannels', MutedChannels, {showTitle: false});
    }
}

window.registerPlugin(manifest.id, new Plugin());
