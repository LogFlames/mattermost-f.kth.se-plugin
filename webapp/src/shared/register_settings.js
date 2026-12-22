import lazyComponent from './components/lazy_component';
import {SelectChannel} from './components/admin_settings/selectors';

const DEFAULT_OPTIONS = {showTitle: true};

// Registers custom admin console settings. Each value is a component, or
// [component, options] to override the default {showTitle: true}.
export function registerSettings(registry, settings) {
    for (const [key, setting] of Object.entries(settings)) {
        const [component, options = DEFAULT_OPTIONS] = Array.isArray(setting) ? setting : [setting];
        registry.registerAdminConsoleCustomSetting(key, component, options);
    }
}

// Registers the error and audit channel selectors shared by every plugin.
export function registerReportingSettings(registry, keyPrefix = '') {
    registerSettings(registry, {
        [`${keyPrefix}ErrorChannelID`]: SelectChannel,
        [`${keyPrefix}AuditChannelID`]: SelectChannel,
    });
}

export const lazyMistralModelSetting = (pluginId) => lazyComponent(
    () => import('./components/admin_settings/mistral_model').then(({createMistralModelSetting: create}) => ({default: create(pluginId)})),
);
