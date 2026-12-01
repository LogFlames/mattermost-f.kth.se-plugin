import manifest from '../../plugins/statistics/plugin.json';

import StatsPage from './components/stats/stats_page';
import SelectChannel from './components/admin_settings/single_type_input/select_channel';

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerCustomRoute('/stats', StatsPage);
    }
}

window.registerPlugin(manifest.id, new Plugin());
