import manifest from '../../plugin.json';
import {SelectChannel, SelectPublicChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

const MistralModelSetting = lazyComponent(
    () => import('../../../../webapp/src/shared/components/admin_settings/mistral_model').then(({createMistralModelSetting}) => ({default: createMistralModelSetting(manifest.id)})),
);

class Plugin {
    initialize(registry) {
        for (const key of ['SourceChannelsSV', 'SourceChannelsEN']) {
            registry.registerAdminConsoleCustomSetting(key, SelectPublicChannels, {showTitle: true});
        }
        for (const key of ['CurrentChannel', 'DailySV', 'DailyEN', 'WeeklySV', 'WeeklyEN', 'ErrorChannelID', 'AuditChannelID']) {
            registry.registerAdminConsoleCustomSetting(key, SelectChannel, {showTitle: true});
        }
        registry.registerAdminConsoleCustomSetting('Model', MistralModelSetting, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
