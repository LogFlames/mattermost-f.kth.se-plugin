import {useEffect, useMemo, useState} from 'react';
import Client4 from 'mattermost-redux/client/client4';

const pageSize = 200;

export function useClient(config) {
    return useMemo(() => {
        const client = new Client4();
        client.setUrl((config?.ServiceSettings?.SiteURL || '').replace(/\/$/, ''));
        return client;
    }, [config?.ServiceSettings?.SiteURL]);
}

async function loadTeams(client) {
    const teams = [];
    for (let page = 0; ; page++) {
        // eslint-disable-next-line no-await-in-loop
        const batch = await client.getTeams(page, pageSize);
        teams.push(...batch.filter((team) => !team.delete_at));
        if (batch.length < pageSize) {
            break;
        }
    }
    return teams.sort((a, b) => a.display_name.localeCompare(b.display_name));
}

// useAllTeams loads every team so the state of teams without settings is visible too.
export function useAllTeams(client) {
    const [state, setState] = useState({teams: [], loading: true, error: ''});
    useEffect(() => {
        let cancelled = false;
        loadTeams(client).then((teams) => {
            if (!cancelled) {
                setState({teams, loading: false, error: ''});
            }
        }, (error) => {
            if (!cancelled) {
                setState({teams: [], loading: false, error: error.message || 'Could not load teams.'});
            }
        });
        return () => {
            cancelled = true;
        };
    }, [client]);
    return state;
}

export const styles = {
    table: {borderCollapse: 'collapse', width: '100%', marginTop: 8},
    cell: {padding: '6px 8px', borderBottom: '1px solid rgba(0,0,0,.12)', verticalAlign: 'middle', textAlign: 'left'},
    number: {width: 90},
    badge: {display: 'inline-block', marginLeft: 8, padding: '1px 8px', borderRadius: 10, fontSize: 11, background: '#ffd470', color: '#3f3200'},
    overridden: {background: 'rgba(255, 212, 112, .18)'},
    error: {color: '#d24b4e', marginTop: 8},
    muted: {opacity: 0.7},
};
