import {registerReportingSettings, registerSettings} from './register_settings';

describe('registerSettings', () => {
    it('defaults to showing titles and honours explicit options', () => {
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        const A = () => null;
        const B = () => null;
        registerSettings(registry, {A, B: [B, {showTitle: false}]});
        expect(registry.registerAdminConsoleCustomSetting.mock.calls).toEqual([
            ['A', A, {showTitle: true}],
            ['B', B, {showTitle: false}],
        ]);
    });

    it('registers prefixed error and audit channel keys', () => {
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerReportingSettings(registry, 'Bot_');
        expect(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key]) => key)).toEqual(['Bot_ErrorChannelID', 'Bot_AuditChannelID']);
    });
});
