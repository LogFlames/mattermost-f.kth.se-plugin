import manifest from '../../plugin.json';

import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
