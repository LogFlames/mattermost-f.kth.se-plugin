import manifest from '../../plugin.json';

import AdminPage from './components/admin_page';

class Plugin {
    initialize(registry) {
        registry.registerCustomRoute('/admin', AdminPage);
    }
}

window.registerPlugin(manifest.id, new Plugin());
