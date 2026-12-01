import manifest from '../../plugins/statistics/plugin.json';

import StatsPage from './components/stats/stats_page';

test('registers the statistics page under the statistics plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./statistics_index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const plugin = registerPlugin.mock.calls[0][1];
        const registry = {registerCustomRoute: jest.fn(), registerAdminConsoleCustomSetting: jest.fn()};
        plugin.initialize(registry);
        expect(registry.registerCustomRoute).toHaveBeenCalledWith('/stats', StatsPage);
    } finally {
        delete window.registerPlugin;
    }
});
