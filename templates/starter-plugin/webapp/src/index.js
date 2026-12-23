import manifest from '../../plugin.json';
import {registerReportingSettings} from '../../../../webapp/src/shared/register_settings';

class Plugin {
    initialize(registry) {
        registerReportingSettings(registry);
    }
}

window.registerPlugin(manifest.id, new Plugin());
