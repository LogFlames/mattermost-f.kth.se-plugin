import manifest from '../../plugin.json';
import {SelectChannel, SelectChannels, SelectTeams, SelectUsers} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import {registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

class Plugin {
    initialize(registry) {
        registerReportingSettings(registry);
        registerSettings(registry, {
            KeycloakModerationLogChannelID: SelectChannel,
            InternationalStudents_Users: SelectUsers,
            InternationalStudents_DefaultSwedishTeams: SelectTeams,
            InternationalStudents_DefaultEnglishTeams: SelectTeams,
            InternationalStudents_DefaultChannels: SelectChannels,
            InternationalStudents_EnglishChannels: SelectChannels,
        });
    }
}

window.registerPlugin(manifest.id, new Plugin());
