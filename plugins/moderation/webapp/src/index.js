import manifest from '../../plugin.json';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';
import {registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

const MentionLimits = lazyComponent(() => import('./components/mention_limits'));

class Plugin {
    initialize(registry) {
        registerReportingSettings(registry);
        registerSettings(registry, {MentionLimits_Config: MentionLimits});
    }
}

window.registerPlugin(manifest.id, new Plugin());
