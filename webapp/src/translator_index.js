import manifest from '../../plugins/translator/plugin.json';

import TranslatorChannels from './components/admin_settings/translator_channels';
import {createMistralModelSetting} from './components/admin_settings/mistral_model';
import SelectChannel from './components/admin_settings/single_type_input/select_channel';
import SelectChannels from './components/admin_settings/single_type_input/select_channels';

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
