import manifest from '../../plugin.json';
import {SelectChannel, SelectChannels, SelectTeams} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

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
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('AuditChannelID', SelectChannel, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('OnboardingAuthMethods', OnboardingAuthMethods, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('OnboardingDefaultTeams', SelectTeams, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ModeratorBot_Channels', SelectChannels, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ReactionChannels', ReactionChannels, {showTitle: true});
        registerTeamLeaveCleanup(registry, store);
        this.removeInterfaceFixes = createInterfaceFixes(registry, store);
    }

    uninitialize() {
        this.removeInterfaceFixes?.();
    }
}

window.registerPlugin(manifest.id, new Plugin());
