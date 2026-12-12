import manifest from '../../plugin.json';

import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

const MentionLimits = lazyComponent(() => import('./components/mention_limits'));

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('MentionLimits_Config', MentionLimits, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
