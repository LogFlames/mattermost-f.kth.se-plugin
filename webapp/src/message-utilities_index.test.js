import manifest from '../../plugins/message-utilities/plugin.json';

test('registers message utility settings under their plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./message-utilities_index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerAdminConsoleCustomSetting.mock.calls.map(([key]) => key)).toEqual([
            'ErrorChannelID',
            'AuditChannelID',
            'ModeratorBot_Channels',
            'JoinLeaveFree_BotUserId',
            'LoggingChannelID',
        ]);
    } finally {
        delete window.registerPlugin;
    }
});
