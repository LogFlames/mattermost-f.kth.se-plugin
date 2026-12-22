import manifest from '../../plugin.json';
import {SelectTeams, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';
import {registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

const EmojiRules = lazyComponent(() => import('./components/emoji_rules'));

class Plugin {
    initialize(registry) {
        registerReportingSettings(registry);
        registerSettings(registry, {
            Fohsare: SelectUsers,
            Teams: SelectTeams,
            EmojiRules,
        });
    }
}

window.registerPlugin(manifest.id, new Plugin());
