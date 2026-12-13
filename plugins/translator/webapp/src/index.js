import manifest from '../../plugin.json';
import {SelectChannel, SelectChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

const TranslatorChannels = lazyComponent(() => import('./components/translator_channels'));
const MistralModelSetting = lazyComponent(
    () => import('../../../../webapp/src/shared/components/admin_settings/mistral_model').then(({createMistralModelSetting}) => ({default: createMistralModelSetting(manifest.id)})),
);

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('TranslatorBot_Custom_ChannelList', TranslatorChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('TranslatorBot_Custom_ExcludedChannels', SelectChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('TranslatorBot_ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('TranslatorBot_AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('TranslatorBot_MistralModel', MistralModelSetting, {showTitle: true});
    }
}

window.registerPlugin(manifest.id, new Plugin());
