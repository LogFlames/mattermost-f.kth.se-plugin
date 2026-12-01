import manifest from '../../plugins/message-utilities/plugin.json';

import SelectChannels from './components/admin_settings/single_type_input/select_channels';
import SelectChannel from './components/admin_settings/single_type_input/select_channel';
import JoinLeaveFreeBotUserId from './components/admin_settings/single_type_input/join_leave_free_bot_user_id';
import LoggingChannelId from './components/admin_settings/single_type_input/logging_channel_id';

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ModeratorBot_Channels', SelectChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('JoinLeaveFree_BotUserId', JoinLeaveFreeBotUserId, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('LoggingChannelID', LoggingChannelId, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
