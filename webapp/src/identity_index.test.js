import manifest from '../../plugins/identity/plugin.json';

test('registers identity settings under the identity plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./identity_index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key]) => key)).toEqual([
            'ErrorChannelID',
            'AuditChannelID',
            'KeycloakModerationLogChannelID',
            'InternationalStudents_Users',
            'InternationalStudents_DefaultSwedishTeams',
            'InternationalStudents_DefaultEnglishTeams',
            'InternationalStudents_DefaultChannels',
            'InternationalStudents_EnglishChannels',
            'OIDCOnboarding_DefaultTeams',
        ]);
    } finally {
        delete window.registerPlugin;
    }
});
