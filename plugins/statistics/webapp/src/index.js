import React from 'react';
import PropTypes from 'prop-types';

import manifest from '../../plugin.json';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';
import {registerReportingSettings, registerSettings} from '../../../../webapp/src/shared/register_settings';

const StatsPage = lazyComponent(() => import('./components/stats_page'));

function StatisticsLink({config}) {
    const siteURL = (config?.ServiceSettings?.SiteURL || '').replace(/\/$/, '');
    return <a href={`${siteURL}/plug/${manifest.id}/stats`}>{'Open statistics page'}</a>;
}

StatisticsLink.propTypes = {config: PropTypes.object};

class Plugin {
    initialize(registry) {
        registerSettings(registry, {StatisticsLink});
        registerReportingSettings(registry);
        registry.registerCustomRoute('/stats', StatsPage);
    }
}

window.registerPlugin(manifest.id, new Plugin());
