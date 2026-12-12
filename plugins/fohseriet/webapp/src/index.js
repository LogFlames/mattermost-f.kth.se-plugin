import manifest from '../../plugin.json';
import {SelectChannel, SelectTeams, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

const EmojiRules = lazyComponent(() => import('./components/emoji_rules'));

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('Fohsare', SelectUsers, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('Teams', SelectTeams, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('EmojiRules', EmojiRules, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
