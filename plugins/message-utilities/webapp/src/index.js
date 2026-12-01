import manifest from '../../plugin.json';

import createSelectSetting from '../../../../webapp/src/shared/components/admin_settings/select_setting_factory';
import {LoggingChannel, SelectChannel, SelectChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';

const JoinLeaveFreeBotUser = createSelectSetting({
    type: 'users',
    placeholder: 'Select bot user id',
});

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ModeratorBot_Channels', SelectChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('JoinLeaveFree_BotUserId', JoinLeaveFreeBotUser, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('LoggingChannelID', LoggingChannel, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
