import manifest from '../../plugin.json';
import {SelectChannel, SelectChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

const JoinLeaveFreeBotUser = lazyComponent(
    () => import('./settings').then(({JoinLeaveFreeBotUser: Component}) => ({default: Component})),
);
const ReactionChannels = lazyComponent(
    () => import('./settings').then(({ReactionChannels: Component}) => ({default: Component})),
);

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ModeratorBot_Channels', SelectChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('JoinLeaveFree_BotUserId', JoinLeaveFreeBotUser, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ReactionChannels', ReactionChannels, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
