import manifest from '../../plugins/identity/plugin.json';

import SelectChannel from './components/admin_settings/single_type_input/select_channel';
import SelectChannels from './components/admin_settings/single_type_input/select_channels';
import SelectTeams from './components/admin_settings/single_type_input/select_teams';
import SelectUsers from './components/admin_settings/single_type_input/select_users';

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('KeycloakModerationLogChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('InternationalStudents_Users', SelectUsers, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('InternationalStudents_DefaultSwedishTeams', SelectTeams, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('InternationalStudents_DefaultEnglishTeams', SelectTeams, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('InternationalStudents_DefaultChannels', SelectChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('InternationalStudents_EnglishChannels', SelectChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('OIDCOnboarding_DefaultTeams', SelectTeams, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
