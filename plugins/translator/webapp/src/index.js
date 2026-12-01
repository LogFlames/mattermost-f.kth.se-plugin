import manifest from '../../plugin.json';
import {SelectChannel, SelectChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';

import TranslatorChannels from './components/translator_channels';
import {createMistralModelSetting} from './components/mistral_model';

const MistralModelSetting = createMistralModelSetting(manifest.id);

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
