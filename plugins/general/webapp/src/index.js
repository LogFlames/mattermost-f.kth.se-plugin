import manifest from '../../plugin.json';
import {SelectChannels, SelectTeams} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';
import {registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

import {createInterfaceFixes} from './interface_fixes';
import {registerTeamLeaveCleanup} from './team_leave_cleanup';

const ReactionChannels = lazyComponent(
    () => import('./settings').then(({ReactionChannels: Component}) => ({default: Component})),
);
const OnboardingAuthMethods = lazyComponent(
    () => import('./settings').then(({OnboardingAuthMethods: Component}) => ({default: Component})),
);

class Plugin {
    initialize(registry, store) {
        registerReportingSettings(registry);
        registerSettings(registry, {
            OnboardingAuthMethods,
            OnboardingDefaultTeams: SelectTeams,
            ModeratorBot_Channels: SelectChannels,
            ReactionChannels,
        });
        registerTeamLeaveCleanup(registry, store);
        this.removeInterfaceFixes = createInterfaceFixes(registry, store);
    }

    uninitialize() {
        this.removeInterfaceFixes?.();
    }
}

window.registerPlugin(manifest.id, new Plugin());
