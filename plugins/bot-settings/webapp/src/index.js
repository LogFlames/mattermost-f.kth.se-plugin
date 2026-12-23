import manifest from '../../plugin.json';
import {SelectChannel, SelectUser, SelectUsers, SelectGroups} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';
import {registerSettings} from '../../../../webapp/src/shared/register_settings';

const Channels = lazyComponent(() => import('./components/channels'));
const Committees = lazyComponent(() => import('./components/committees'));

class Plugin {
    initialize(registry) {
        registerSettings(registry, {
            ErrorChannelID: SelectChannel,
            WebsitePublisherBotID: SelectUser,
            WebsitePublisherChannels: Channels,
            WebsitePublisherCommittees: Committees,
            WebsitePublisherGlobalUsers: SelectUsers,
            WebsitePublisherGlobalGroups: SelectGroups,
        });
    }
}

window.registerPlugin(manifest.id, new Plugin());
