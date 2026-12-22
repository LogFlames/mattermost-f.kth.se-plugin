import manifest from '../../plugin.json';
import {SelectChannel, SelectPublicChannels} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import {lazyMistralModelSetting, registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

class Plugin {
    initialize(registry) {
        registerReportingSettings(registry);
        registerSettings(registry, {
            SourceChannelsSV: SelectPublicChannels,
            SourceChannelsEN: SelectPublicChannels,
            CurrentChannel: SelectChannel,
            DailySV: SelectChannel,
            DailyEN: SelectChannel,
            WeeklySV: SelectChannel,
            WeeklyEN: SelectChannel,
            Model: lazyMistralModelSetting(manifest.id),
        });
    }
}

window.registerPlugin(manifest.id, new Plugin());
