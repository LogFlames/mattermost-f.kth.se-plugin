import manifest from '../../plugin.json';

import createSelectSetting from '../../../../webapp/src/shared/components/admin_settings/select_setting_factory';

import {SelectChannel, SelectChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';

import MentionBlock from './components/mention_block';
import MentionLimits from './components/mention_limits';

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
        registry.registerAdminConsoleCustomSetting('MentionLimits_Config', MentionLimits, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('MentionBlock_Config', MentionBlock, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
