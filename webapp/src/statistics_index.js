import manifest from '../../plugins/statistics/plugin.json';

import StatsPage from './components/stats/stats_page';

class Plugin {
    initialize(registry) {
        registry.registerCustomRoute('/stats', StatsPage);
    }
}

window.registerPlugin(manifest.id, new Plugin());
