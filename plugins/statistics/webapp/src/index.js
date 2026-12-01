import manifest from '../../plugin.json';
import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';

import StatsPage from './components/stats_page';

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerCustomRoute('/stats', StatsPage);
    }
}

window.registerPlugin(manifest.id, new Plugin());
