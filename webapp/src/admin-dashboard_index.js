import manifest from '../../plugins/admin-dashboard/plugin.json';

import AdminPage from './components/admin_dashboard/admin_page';

class Plugin {
    initialize(registry) {
        registry.registerCustomRoute('/admin', AdminPage);
    }
}

window.registerPlugin(manifest.id, new Plugin());
