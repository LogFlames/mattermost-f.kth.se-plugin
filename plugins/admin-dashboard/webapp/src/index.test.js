import React from 'react';
import ReactDOM from 'react-dom';

import manifest from '../../plugin.json';

test('registers the central admin route under its plugin', async () => {
    const registerPlugin = jest.fn();
    window.registerPlugin = registerPlugin;
    try {
        await import('./index');
        expect(registerPlugin).toHaveBeenCalledWith(manifest.id, expect.anything());
        const registry = {registerCustomRoute: jest.fn(), registerAdminConsoleCustomSetting: jest.fn()};
        registerPlugin.mock.calls[0][1].initialize(registry);
        expect(registry.registerCustomRoute).toHaveBeenCalledWith('/admin', expect.anything());
        expect(registry.registerAdminConsoleCustomSetting).toHaveBeenCalledWith('DashboardLink', expect.any(Function), {showTitle: true});

        const Link = registry.registerAdminConsoleCustomSetting.mock.calls[0][1];
        const container = document.createElement('div');
        ReactDOM.render(<Link config={{ServiceSettings: {SiteURL: 'https://example.org/mattermost/'}}}/>, container);
        expect(container.querySelector('a').getAttribute('href')).toBe(`https://example.org/mattermost/plug/${manifest.id}/admin`);
        ReactDOM.unmountComponentAtNode(container);
    } finally {
        delete window.registerPlugin;
    }
});
