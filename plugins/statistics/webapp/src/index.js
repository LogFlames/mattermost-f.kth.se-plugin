import React from 'react';
import PropTypes from 'prop-types';

import manifest from '../../plugin.json';
import {SelectChannel} from '../../../../webapp/src/shared/components/admin_settings/selectors';
import lazyComponent from '../../../../webapp/src/shared/components/lazy_component';

const StatsPage = lazyComponent(() => import('./components/stats_page'));

function StatisticsLink({config}) {
    const siteURL = (config?.ServiceSettings?.SiteURL || '').replace(/\/$/, '');
    return <a href={`${siteURL}/plug/${manifest.id}/stats`}>{'Open statistics page'}</a>;
}

StatisticsLink.propTypes = {config: PropTypes.object};

class Plugin {
    initialize(registry) {
        registry.registerAdminConsoleCustomSetting('StatisticsLink', StatisticsLink, {showTitle: true});
        registry.registerAdminConsoleCustomSetting('ErrorChannelID', SelectChannel, {showTitle: true});
        registry.registerCustomRoute('/stats', StatsPage);
    }
}

window.registerPlugin(manifest.id, new Plugin());
