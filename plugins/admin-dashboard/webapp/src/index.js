import React from 'react';
import PropTypes from 'prop-types';

import manifest from '../../plugin.json';

import AdminPage from './components/admin_page';

function DashboardLink({config}) {
    const siteURL = (config?.ServiceSettings?.SiteURL || '').replace(/\/$/, '');
    return <a href={`${siteURL}/plug/${manifest.id}/admin`}>{'Open admin dashboard'}</a>;
}

DashboardLink.propTypes = {config: PropTypes.object};

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('DashboardLink', DashboardLink, {showTitle: true});
        registry.registerCustomRoute('/admin', AdminPage);
    }
}

window.registerPlugin(manifest.id, new Plugin());
