import manifest from '../../plugins/admin-dashboard/plugin.json';

test('registers the central admin route under its plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./admin-dashboard_index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerCustomRoute: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerCustomRoute).toHaveBeenCalledWith('/admin', expect.anything());
    } finally {
        delete window.registerPlugin;
    }
});
