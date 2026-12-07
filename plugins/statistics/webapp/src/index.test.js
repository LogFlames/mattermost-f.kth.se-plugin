import React from 'react';
import ReactDOM from 'react-dom';

import manifest from '../../plugin.json';

import StatsPage from './components/stats_page';

test('registers the statistics page under the statistics plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const plugin = registerPlugin.mock.calls[0][1];
        const registry = {registerCustomRoute: jest.fn(), registerAdminConsoleCustomSetting: jest.fn()};
        plugin.initialize(registry);
        expect(registry.registerCustomRoute).toHaveBeenCalledWith('/stats', StatsPage);
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('StatisticsLink', expect.any(Function), {showTitle: true});

        const Link = registry.registerAdminConsoleCustomSetting.mock.calls[0][1];
        const container = document.createElement('div');
        ReactDOM.render(<Link config={{ServiceSettings: {SiteURL: 'https://example.org/mattermost/'}}}/>, container);
        expect(container.querySelector('a').getAttribute('href')).toBe(`https://example.org/mattermost/plug/${manifest.id}/stats`);
        ReactDOM.unmountComponentAtNode(container);
    } finally {
        delete window.registerPlugin;
    }
});
