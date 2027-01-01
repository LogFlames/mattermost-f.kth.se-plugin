import React, {useEffect, useState} from 'react';
import PropTypes from 'prop-types';

const levelLabels = {ok: 'OK', info: 'Info', off: 'Off', warning: 'Warning', error: 'Error'};
const levelRank = {error: 0, warning: 1, info: 2, ok: 3, off: 4};

async function loadPluginStatus(client, manifest, statuses) {
    const installed = statuses.find((entry) => entry.plugin_id === manifest.id);
    const plugin = {manifest, installed: Boolean(installed), running: installed?.state === 2, version: installed?.version || '', items: null, error: ''};
    if (!plugin.running) {
        return plugin;
    }
    try {
        const data = await client.doFetch(`${client.getUrl()}/plugins/${manifest.id}/admin/status`, {method: 'get'});
        if (data?.version !== 1 || !Array.isArray(data.items)) {
            throw new Error('Invalid status response.');
        }
        plugin.items = data.items;
    } catch (err) {
        if (err?.status_code !== 404) {
            plugin.error = err.message || 'Could not load status.';
        }
    }
    return plugin;
}

function pluginLevel(plugin) {
    if (!plugin.installed) {
        return 'off';
    }
    if (!plugin.running || plugin.error) {
        return 'error';
    }
    return (plugin.items || []).reduce((worst, item) => (levelRank[item.level] < levelRank[worst] ? item.level : worst), 'ok');
}

export default function StatusPage({client, manifests}) {
    const [plugins, setPlugins] = useState(null);
    const [error, setError] = useState('');
    const [refresh, setRefresh] = useState(0);

    useEffect(() => {
        let active = true;
        async function load() {
            setError('');
            let statuses = [];
            try {
                statuses = await client.getPluginStatuses();
            } catch (err) {
                if (active) {
                    setError(err.message || 'Could not load plugin states.');
                }
            }
            const loaded = await Promise.all(manifests.map((manifest) => loadPluginStatus(client, manifest, Array.isArray(statuses) ? statuses : [])));
            if (active) {
                setPlugins(loaded);
            }
        }
        load();
        return () => {
            active = false;
        };
    }, [client, manifests, refresh]);

    return (
        <section aria-label='Plugin status'>
            <div className='admin-panel'>
                <div className='admin-preview-header'>
                    <h2>{'Status'}</h2>
                    <button
                        type='button'
                        disabled={!plugins}
                        onClick={() => {
                            setPlugins(null);
                            setRefresh((value) => value + 1);
                        }}
                    >{'Refresh'}</button>
                </div>
                <p className='admin-muted'>{'Read-only overview of each plugin’s settings and pending work. Nothing here changes state.'}</p>
                {error && (
                    <p
                        className='admin-error'
                        role='alert'
                    >{error}</p>
                )}
                {!plugins && <p role='status'>{'Loading status…'}</p>}
            </div>
            {plugins && (
                <div className='admin-status-grid'>
                    {plugins.map((plugin) => {
                        const level = pluginLevel(plugin);
                        let state = 'Running';
                        if (!plugin.installed) {
                            state = 'Not installed';
                        } else if (!plugin.running) {
                            state = 'Not running';
                        }
                        return (
                            <article
                                key={plugin.manifest.id}
                                className='admin-panel admin-status-card'
                                aria-label={plugin.manifest.name}
                            >
                                <div className='admin-preview-header'>
                                    <h3>{plugin.manifest.name}</h3>
                                    <span className={`admin-level admin-level-${level}`}>{levelLabels[level]}</span>
                                </div>
                                <p className='admin-muted'>{`${state}${plugin.version ? ` · v${plugin.version}` : ''}`}</p>
                                {plugin.error && <p className='admin-error'>{plugin.error}</p>}
                                {plugin.running && !plugin.error && !plugin.items && <p className='admin-muted'>{'This plugin does not report status.'}</p>}
                                {plugin.items && (
                                    <dl>
                                        {plugin.items.map((item, index) => (
                                            <div
                                                key={`${item.label}:${index}`}
                                                className={`admin-status-item admin-level-${item.level}`}
                                            >
                                                <dt>{item.label}</dt>
                                                <dd>
                                                    {item.value}
                                                    {item.detail && <small>{item.detail}</small>}
                                                </dd>
                                            </div>
                                        ))}
                                    </dl>
                                )}
                            </article>
                        );
                    })}
                </div>
            )}
        </section>
    );
}

StatusPage.propTypes = {
    client: PropTypes.object.isRequired,
    manifests: PropTypes.arrayOf(PropTypes.object).isRequired,
};
