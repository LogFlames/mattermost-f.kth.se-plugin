import manifest from '../../plugin.json';

test('registers translator settings under the translator plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key]) => key).sort()).toEqual([
            'TranslatorBot_AuditChannelID',
            'TranslatorBot_Custom_ChannelList',
            'TranslatorBot_Custom_ExcludedChannels',
            'TranslatorBot_ErrorChannelID',
            'TranslatorBot_MistralModel',
        ]);
    } finally {
        delete window.registerPlugin;
    }
});
