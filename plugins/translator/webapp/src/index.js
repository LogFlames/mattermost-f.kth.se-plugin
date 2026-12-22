import manifest from '../../plugin.json';
import {SelectChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';
import {lazyMistralModelSetting, registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

const TranslatorChannels = lazyComponent(() => import('./components/translator_channels'));

class Plugin {
    initialize(registry) {
        registerReportingSettings(registry, 'TranslatorBot_');
        registerSettings(registry, {
            TranslatorBot_Custom_ChannelList: TranslatorChannels,
            TranslatorBot_Custom_ExcludedChannels: SelectChannels,
            TranslatorBot_MistralModel: lazyMistralModelSetting(manifest.id),
        });
    }
}

window.registerPlugin(manifest.id, new Plugin());
