import manifest from '../../plugin.json';

import {SelectChannel, SelectChannels, SelectTeams, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';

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
