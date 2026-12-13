import manifest from '../../plugin.json';
import {SelectChannel, SelectChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

import {createInterfaceFixes} from './interface_fixes';

const ReactionChannels = lazyComponent(
    () => import('./settings').then(({ReactionChannels: Component}) => ({default: Component})),
);

class Plugin {
    initialize(registry, store) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ModeratorBot_Channels', SelectChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ReactionChannels', ReactionChannels, {showTitle: true});
        this.removeInterfaceFixes = createInterfaceFixes(registry, store);
    }

    uninitialize() {
        this.removeInterfaceFixes?.();
    }
}

window.registerPlugin(manifest.id, new Plugin());
