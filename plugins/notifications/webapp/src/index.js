import manifest from '../../plugin.json';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';
import {registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

const NotificationFreeChannels = lazyComponent(
    () => import('./selector_bot_channels').then(({NotificationFreeChannels: Component}) => ({default: Component})),
);
const MutedChannels = lazyComponent(
    () => import('./selector_bot_channels').then(({MutedChannels: Component}) => ({default: Component})),
);

class Plugin {
    initialize(registry) {
        registerReportingSettings(registry);
        registerSettings(registry, {
            NotificationFreeChannels: [NotificationFreeChannels, {showTitle: false}],
            MutedChannels: [MutedChannels, {showTitle: false}],
        });
    }
}

window.registerPlugin(manifest.id, new Plugin());
