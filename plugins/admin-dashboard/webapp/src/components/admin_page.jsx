import React, {useEffect, useMemo, useRef, useState} from 'react';
import PropTypes from 'prop-types';
import {connect} from 'react-redux';
import {Client4} from 'mattermost-redux/client';
import {isCurrentUserSystemAdmin} from 'mattermost-redux/selectors/entities/users';

import defaultChannelsManifest from '../../../../default-channels/plugin.json';
import generalManifest from '../../../../general/plugin.json';
import keycloakManifest from '../../../../keycloak/plugin.json';
import digestManifest from '../../../../digest/plugin.json';
import ChannelsInput from '../../../../../webapp/src/shared/components/admin_settings/inputs/channels_input';
import TeamsInput from '../../../../../webapp/src/shared/components/admin_settings/inputs/teams_input';

import styles, {selectStyles} from './styles';

const actions = [
    {id: 'categories', capability: 'categories', owner: defaultChannelsManifest, access: 'team', family: 'default', fields: ['team', 'channel'], previewRoute: 'preview', applyRoute: 'execute', label: 'Sync categories', command: '/force_sync_categories', description: 'Move channels to their default categories, including those in Favorites.'},
    {id: 'international_onboarding', capability: 'international_onboarding', owner: keycloakManifest, access: 'system', family: 'keycloak', fields: ['username'], previewRoute: 'preview', applyRoute: 'execute', label: 'Re-run international onboarding', command: '/force_sync_internationals', description: 'Check one user in Keycloak and, if international, re-run every onboarding step: teams, channels, tracking, category placement, and muting.'},
    {id: 'default_set', capability: 'default_set', owner: defaultChannelsManifest, access: 'team', family: 'default', fields: ['team', 'channel'], previewRoute: 'preview', applyRoute: 'execute', label: 'Set default channel', command: '/default_channel set', description: 'Add current and future team members automatically.'},
    {id: 'default_unset', capability: 'default_unset', owner: defaultChannelsManifest, access: 'team', family: 'default', fields: ['team', 'channel'], previewRoute: 'preview', applyRoute: 'execute', label: 'Unset default channel', command: '/default_channel unset', description: 'Stop automatic additions without removing existing members.'},
    {id: 'mass_add', capability: 'mass_add', owner: generalManifest, access: 'team', family: 'default', fields: ['team', 'channel'], previewRoute: 'preview', applyRoute: 'execute', label: 'Add team members', command: '/mass_add', description: 'Add current team members to one channel.'},
    {id: 'town_square_switch', capability: 'town_square_switch', owner: generalManifest, access: 'system', family: 'default', fields: ['team', 'channel', 'name'], previewRoute: 'preview', applyRoute: 'execute', label: 'Switch Town Square', command: 'Dashboard only', description: 'Make another public channel the team’s Town Square, give the current Town Square a new URL name, and add current non-guest team members to the new one.'},
    {id: 'team_rename', capability: 'team_rename', owner: generalManifest, access: 'system', family: 'default', fields: ['team', 'name'], previewRoute: 'preview', applyRoute: 'execute', label: 'Change team URL', command: 'Dashboard only', description: 'Change the team’s URL name. The display name is unchanged and old links stop working.'},
    {id: 'post_search', capability: 'post_search', owner: generalManifest, access: 'system', family: 'default', fields: ['search'], previewRoute: 'post-search', applyRoute: null, label: 'Search posts', command: 'Regular expression', description: 'Find the 100 newest posts matching a regular expression in selected channels, or in every public channel of selected teams. Channel membership is not required.'},
    {id: 'keycloak_new_user', capability: 'keycloak_new_user', owner: keycloakManifest, access: 'system', family: 'keycloak', fields: ['account'], previewRoute: 'preview', applyRoute: 'execute', label: 'Create Keycloak account', command: '/keycloak new-user', description: 'Create a non-international account with a temporary password.'},
    {id: 'keycloak_inspect', capability: 'keycloak_inspect', owner: keycloakManifest, access: 'system', family: 'keycloak', fields: ['username'], previewRoute: 'keycloak-account', applyRoute: null, label: 'Inspect Keycloak account', command: '/keycloak get', description: 'View a user’s Mattermost authentication and linked Keycloak profile.'},
    {id: 'digest_test', capability: 'digest_test', owner: digestManifest, access: 'system', family: 'digest', fields: [], previewRoute: 'digest-preview', applyRoute: 'digest-publish', label: 'Test digest', command: 'Dagblad', description: 'Generate a test digest without advancing scheduled coverage. Generation can take a few minutes and uses Mistral tokens, so it has a nonzero cost.'},
    {id: 'digest_clear_coverage', capability: 'digest_clear_coverage', owner: digestManifest, access: 'system', family: 'digest', fields: [], previewRoute: null, applyRoute: 'digest-clear-state', label: 'Clear digest coverage', command: 'Dagblad', description: 'Reset daily and weekly coverage for all teams using their configured initial look-back periods. Pending digest work is never cleared.'},
];
const actionCategories = [
    {owner: generalManifest, label: 'General'},
    {owner: defaultChannelsManifest, label: 'Default channels'},
    {owner: keycloakManifest, label: 'Keycloak'},
    {owner: digestManifest, label: 'Dagblad'},
];
const pageSize = 25;

async function loadActionCategory(client, category) {
    const {owner} = category;
    try {
        const capabilities = await client.doFetch(`${client.getUrl()}/plugins/${owner.id}/admin/capabilities`, {method: 'get'});
        if (capabilities?.version !== 1) {
            return null;
        }
        if (!Array.isArray(capabilities.actions)) {
            throw new Error('Invalid dashboard capabilities.');
        }
        const advertised = actions.filter((entry) => entry.owner.id === owner.id && capabilities.actions.includes(entry.capability));
        return advertised.length ? {...category, actions: advertised} : null;
    } catch (err) {
        if (![404, 503].includes(err?.status_code)) {
            // eslint-disable-next-line no-console
            console.warn(`Could not load dashboard capabilities for ${owner.name}.`, err);
        }
        return null;
    }
}

export function AdminPage({siteURL = '', currentUserID, systemAdmin = false}) {
    const client = useMemo(() => {
        const instance = Client4;
        instance.setUrl(siteURL.replace(/\/$/, ''));
        return instance;
    }, [siteURL]);
    const [input, setInput] = useState({action: '', team_id: '', channel_id: '', email: '', username: '', first_name: '', last_name: '', name: ''});
    const [visibleCategories, setVisibleCategories] = useState(null);
    const action = visibleCategories?.flatMap((category) => category.actions).find((entry) => entry.id === input.action);
    const owner = action?.owner;
    const internationalOnboarding = input.action === 'international_onboarding';
    const digest = input.action === 'digest_test';
    const digestClear = input.action === 'digest_clear_coverage';
    const digestAction = action?.family === 'digest';
    const baseURL = owner ? `${client.getUrl()}/plugins/${owner.id}/admin` : '';
    const [options, setOptions] = useState({teams: [], channels: [], system_admin: false});
    const [loading, setLoading] = useState(true);
    const [available, setAvailable] = useState(false);
    const [busy, setBusy] = useState('');
    const [error, setError] = useState('');
    const [preview, setPreview] = useState(null);
    const [result, setResult] = useState(null);
    const [accountDetails, setAccountDetails] = useState(null);
    const [searchPattern, setSearchPattern] = useState('');
    const [searchTeams, setSearchTeams] = useState([]);
    const [searchChannels, setSearchChannels] = useState([]);
    const [searchResults, setSearchResults] = useState(null);
    const [digestPreview, setDigestPreview] = useState(null);
    const [digestCadence, setDigestCadence] = useState('daily');
    const [digestLanguage, setDigestLanguage] = useState('sv');
    const [digestDelivery, setDigestDelivery] = useState('preview');
    const [confirmed, setConfirmed] = useState(false);
    const [password, setPassword] = useState('');
    const [search, setSearch] = useState('');
    const [page, setPage] = useState(0);
    const [now, setNow] = useState(Date.now());
    const [refresh, setRefresh] = useState(0);
    const generation = useRef(0);
    const resultHeading = useRef(null);

    useEffect(() => {
        let active = true;
        setVisibleCategories(null);
        async function loadCategories() {
            const categories = await Promise.all(actionCategories.map((category) => loadActionCategory(client, category)));
            if (active) {
                const visible = categories.filter(Boolean);
                const availableIDs = visible.flatMap((category) => category.actions).map((entry) => entry.id);
                setInput((value) => {
                    if (availableIDs.includes(value.action)) {
                        return value;
                    }
                    return {...value, action: availableIDs[0] || '', channel_id: ''};
                });
                setVisibleCategories(visible);
            }
        }
        if (currentUserID && systemAdmin) {
            loadCategories();
        }
        return () => {
            active = false;
        };
    }, [client, siteURL, currentUserID, systemAdmin]);

    useEffect(() => {
        generation.current += 1;
        setPreview(null);
        setPassword('');
        setConfirmed(false);
        setResult(null);
        setAccountDetails(null);
        setSearchResults(null);
        setDigestPreview(null);
        setBusy('');
        setError('');
        return () => {
            generation.current += 1;
        };
    }, [siteURL, currentUserID, systemAdmin]);

    useEffect(() => {
        let active = true;
        if (!currentUserID || !systemAdmin || !action) {
            return () => {
                active = false;
            };
        }
        setLoading(true);
        setAvailable(false);
        const optionsURL = `${baseURL}/options${digestAction ? '' : `?team_id=${encodeURIComponent(input.team_id)}`}`;
        async function loadOptions() {
            try {
                const data = await client.doFetch(optionsURL, {method: 'get'});
                if (active) {
                    if (!Array.isArray(data.teams) || !Array.isArray(data.channels)) {
                        throw new Error('The feature plugin returned invalid options.');
                    }
                    data.teams.sort((a, b) => a.name.localeCompare(b.name));
                    data.channels.sort((a, b) => a.name.localeCompare(b.name));
                    setOptions(data);
                    setAvailable(true);
                    if (!input.team_id && data.teams.length) {
                        setInput((value) => ({...value, team_id: data.teams[0].id}));
                    }
                }
            } catch (err) {
                if (active) {
                    setOptions({teams: [], channels: [], system_admin: false});
                    setError(`${owner.name} is unavailable or incompatible: ${err.message || 'Could not load available actions.'}`);
                }
            } finally {
                if (active) {
                    setLoading(false);
                }
            }
        }
        loadOptions();
        return () => {
            active = false;
        };
    }, [client, currentUserID, systemAdmin, action, owner, baseURL, input.team_id, digestAction, refresh]);

    useEffect(() => {
        const timer = preview || digestPreview ? setInterval(() => setNow(Date.now()), 1000) : null;
        return () => {
            if (timer) {
                clearInterval(timer);
            }
        };
    }, [preview, digestPreview]);

    useEffect(() => {
        if ((preview || result) && resultHeading.current) {
            resultHeading.current.focus();
        }
    }, [preview, result]);

    const changeInput = (values) => {
        generation.current += 1;
        setInput((value) => ({...value, ...values}));
        setPreview(null);
        setResult(null);
        setAccountDetails(null);
        setSearchResults(null);
        setDigestPreview(null);
        setConfirmed(false);
        setPassword('');
        setError('');
        setSearch('');
        setPage(0);
    };
    const requestPreview = async (event) => {
        event.preventDefault();
        if (digestClear) {
            return;
        }
        const version = ++generation.current;
        const inspect = input.action === 'keycloak_inspect';
        const postSearch = input.action === 'post_search';
        let pending = 'previewing';
        if (inspect) {
            pending = 'inspecting';
        } else if (postSearch) {
            pending = 'searching';
        }
        setBusy(pending);
        setError('');
        setPreview(null);
        setConfirmed(false);
        setResult(null);
        setAccountDetails(null);
        setSearchResults(null);
        setDigestPreview(null);
        setPage(0);
        setSearch('');
        try {
            let body = input;
            if (digest) {
                body = {cadence: digestCadence, language: digestLanguage};
            } else if (inspect) {
                body = {username: input.username};
            } else if (postSearch) {
                body = {pattern: searchPattern, team_ids: searchTeams.map((entry) => entry.id), channel_ids: searchChannels.map((entry) => entry.id)};
            } else if (!action.fields.includes('name')) {
                // Owners built before the name field reject unknown fields.
                const {name, ...rest} = input; // eslint-disable-line no-unused-vars
                body = rest;
            }
            const data = await client.doFetch(`${baseURL}/${action.previewRoute}`, {method: 'post', body: JSON.stringify(body)});
            if (version === generation.current) {
                if (digest) {
                    if (!Array.isArray(data.parts) || !Array.isArray(data.excluded) || !data.id || !data.expires_at) {
                        throw new Error('The digest plugin returned an invalid preview.');
                    }
                    setDigestPreview(data);
                } else if (inspect) {
                    setAccountDetails(data);
                } else if (postSearch) {
                    if (!Array.isArray(data.results)) {
                        throw new Error('The General plugin returned invalid search results.');
                    }
                    setSearchResults(data);
                } else {
                    setPreview(data);
                }
                setNow(Date.now());
            }
        } catch (err) {
            if (version === generation.current) {
                let fallback = 'Could not generate a preview. Nothing was applied.';
                if (inspect) {
                    fallback = 'Could not inspect the account.';
                } else if (postSearch) {
                    fallback = 'Could not search posts.';
                }
                setError(err.message || fallback);
            }
        } finally {
            if (version === generation.current) {
                setBusy('');
            }
        }
    };
    const publishDigest = async () => {
        if (!digestPreview || !confirmed || busy || now >= digestPreview.expires_at) {
            return;
        }
        const version = ++generation.current;
        setBusy('publishing');
        setError('');
        setConfirmed(false);
        setDigestPreview(null);
        try {
            const data = await client.doFetch(`${baseURL}/${action.applyRoute}`, {method: 'post', body: JSON.stringify({preview_id: digestPreview.id})});
            if (version === generation.current) {
                setResult({...data, digest: true});
            }
        } catch (err) {
            if (version === generation.current) {
                setError(`${err.message || 'Could not confirm publication.'} Publication may have partially or fully succeeded; check the destination before retrying.`);
            }
        } finally {
            if (version === generation.current) {
                setBusy('');
            }
        }
    };
    const clearDigestCoverage = async () => {
        if (!confirmed || busy) {
            return;
        }
        const version = ++generation.current;
        setBusy('clearing');
        setError('');
        setConfirmed(false);
        setResult(null);
        try {
            const data = await client.doFetch(`${baseURL}/${action.applyRoute}`, {method: 'post', body: JSON.stringify({confirm: true})});
            if (version === generation.current) {
                setResult({...data, digest: true});
                setRefresh((value) => value + 1);
            }
        } catch (err) {
            if (version === generation.current) {
                setError(err.message || 'Could not clear digest coverage. Check the server state before retrying.');
            }
        } finally {
            if (version === generation.current) {
                setBusy('');
            }
        }
    };
    const execute = async () => {
        if (!preview || !confirmed || busy || now >= preview.expires_at) {
            return;
        }
        const version = ++generation.current;
        setBusy('applying');
        setError('');
        setConfirmed(false);
        setPreview(null);
        try {
            const data = await client.doFetch(`${baseURL}/${action.applyRoute}`, {method: 'post', body: JSON.stringify({preview_id: preview.id, password})});
            if (version === generation.current) {
                setResult(data);
                setRefresh((value) => value + 1);
            }
        } catch (err) {
            if (version === generation.current) {
                setError(err.message || 'The request failed; some changes may have been applied. Generate a new preview to check the current state.');
            }
        } finally {
            if (version === generation.current) {
                setPassword('');
                setBusy('');
            }
        }
    };

    const account = input.action === 'keycloak_new_user';
    const inspect = input.action === 'keycloak_inspect';
    const team = options.teams.find((entry) => entry.id === input.team_id);
    const permitted = action?.access === 'system' ? options.system_admin : input.action === 'mass_add' || (team && team.can_manage);
    const needsUser = action?.fields.includes('username');
    const needsChannel = action?.fields.includes('channel');
    const needsName = action?.fields.includes('name');
    const postSearch = input.action === 'post_search';
    const townSquare = options.channels.find((entry) => entry.built_in);
    const channels = options.channels.filter((entry) => {
        if (input.action === 'categories') {
            return Boolean(entry.category);
        }
        if (input.action === 'mass_add') {
            return entry.can_add;
        }
        if (input.action === 'town_square_switch') {
            return !entry.private && !entry.built_in;
        }
        return !entry.built_in && entry.is_default === (input.action === 'default_unset');
    });
    const expired = preview && now >= preview.expires_at;
    let submitLabel = busy === 'previewing' ? 'Generating preview…' : 'Generate preview';
    if (inspect) {
        submitLabel = busy === 'inspecting' ? 'Loading account…' : 'Inspect account';
    } else if (postSearch) {
        submitLabel = busy === 'searching' ? 'Searching…' : 'Search posts';
    }
    const searchScopeEmpty = postSearch && searchTeams.length === 0 && searchChannels.length === 0;
    const changes = preview ? preview.changes.filter((entry) => Object.values(entry).join(' ').toLowerCase().includes(search.toLowerCase())) : [];
    const pages = Math.max(1, Math.ceil(changes.length / pageSize));
    let emptyMessage = 'Choose a team and action, then generate a preview to see the affected users and channels.';
    let previewNotice = 'Generating a preview does not apply changes.';
    if (digest) {
        emptyMessage = 'Choose a digest and generate a preview.';
        previewNotice = 'Generating a preview may update current-information feedback.';
    } else if (digestClear) {
        previewNotice = 'This resets daily and weekly coverage for all teams. Pending digest work is not cleared.';
    } else if (internationalOnboarding) {
        emptyMessage = 'Enter a Mattermost username to preview international onboarding.';
        previewNotice = 'Generating a preview checks Keycloak but does not apply changes.';
    } else if (inspect) {
        emptyMessage = 'Enter a Mattermost username to inspect its linked account.';
        previewNotice = 'This lookup does not change the account.';
    } else if (postSearch) {
        emptyMessage = 'Enter a regular expression and choose teams or channels to search.';
        previewNotice = 'Searching does not change anything. The search is recorded in the audit channel.';
    }
    let resultTitle = 'Completed';
    if (result?.failed) {
        resultTitle = 'Completed with errors';
    } else if (result?.queued > 0) {
        resultTitle = 'Request accepted';
    }

    return (
        <main className='fkth-admin'>
            <style>{styles}</style>
            <div className='admin-content'>
                <header className='admin-header'>
                    <div>
                        <h1>{'Administration'}</h1>
                        <p className='admin-muted'>{'Review changes before running the plugin’s admin commands.'}</p>
                    </div>
                    <span className='admin-badge'>{'Preview → confirm → apply'}</span>
                </header>
                {!currentUserID && <p role='alert'>{'Sign in to use the admin dashboard.'}</p>}
                {currentUserID && !systemAdmin && <p role='alert'>{'Only system admins can access the admin dashboard.'}</p>}
                {currentUserID && systemAdmin && !action && (
                    <p role='status'>{visibleCategories ? 'No administrative actions are available.' : 'Loading administrative actions…'}</p>
                )}
                {currentUserID && systemAdmin && action && (
                    <div className='admin-layout'>
                        <nav aria-label='Administrative actions'>
                            {visibleCategories.map((category) => (
                                <section
                                    key={category.owner.id}
                                    aria-label={category.label}
                                >
                                    <h2>{category.label}</h2>
                                    {category.actions.map((entry) => (
                                        <button
                                            key={entry.id}
                                            type='button'
                                            aria-pressed={input.action === entry.id}
                                            disabled={Boolean(busy)}
                                            onClick={() => changeInput({action: entry.id, channel_id: ''})}
                                        >
                                            <span>{entry.label}</span>
                                            <small>{entry.command}</small>
                                        </button>
                                    ))}
                                </section>
                            ))}
                        </nav>
                        <div className='admin-workspace'>
                            <form
                                className='admin-panel'
                                onSubmit={requestPreview}
                            >
                                <h2>{action.label}</h2>
                                <p className='admin-muted'>{action.description}</p>
                                <fieldset disabled={Boolean(busy) || loading || !available}>
                                    <div className='admin-fields'>
                                        {!account && !needsUser && !digestAction && !postSearch && (
                                            <label htmlFor='admin-team'>{'Team'}
                                                <select
                                                    id='admin-team'
                                                    value={input.team_id}
                                                    required={true}
                                                    onChange={(event) => changeInput({team_id: event.target.value, channel_id: ''})}
                                                >
                                                    <option value=''>{loading ? 'Loading teams…' : 'Choose a team'}</option>
                                                    {options.teams.map((entry) => (
                                                        <option
                                                            key={entry.id}
                                                            value={entry.id}
                                                        >
                                                            {entry.name}
                                                        </option>
                                                    ))}
                                                </select>
                                            </label>
                                        )}
                                        {digest && (
                                            <React.Fragment>
                                                <label htmlFor='admin-digest-cadence'>{'Digest'}
                                                    <select
                                                        id='admin-digest-cadence'
                                                        value={digestCadence}
                                                        onChange={(event) => {
                                                            setDigestCadence(event.target.value);
                                                            changeInput({});
                                                        }}
                                                    >
                                                        <option value='daily'>{'Daily'}</option>
                                                        <option value='weekly'>{'Weekly'}</option>
                                                    </select>
                                                </label>
                                                <label htmlFor='admin-digest-language'>{'Language'}
                                                    <select
                                                        id='admin-digest-language'
                                                        value={digestLanguage}
                                                        onChange={(event) => {
                                                            setDigestLanguage(event.target.value);
                                                            changeInput({});
                                                        }}
                                                    >
                                                        <option value='sv'>{'Swedish'}</option>
                                                        <option value='en'>{'English'}</option>
                                                    </select>
                                                </label>
                                                <label htmlFor='admin-digest-delivery'>{'Delivery'}
                                                    <select
                                                        id='admin-digest-delivery'
                                                        value={digestDelivery}
                                                        onChange={(event) => {
                                                            setDigestDelivery(event.target.value);
                                                            changeInput({});
                                                        }}
                                                    >
                                                        <option value='preview'>{'Private preview only'}</option>
                                                        <option value='publish'>{'Publish to configured channel after review'}</option>
                                                    </select>
                                                </label>
                                            </React.Fragment>
                                        )}
                                        {needsChannel && (
                                            <label htmlFor='admin-channel'>{'Channel'}
                                                <select
                                                    id='admin-channel'
                                                    value={input.channel_id}
                                                    required={input.action !== 'categories'}
                                                    onChange={(event) => changeInput({channel_id: event.target.value})}
                                                >
                                                    <option value=''>{input.action === 'categories' ? 'All channels with a default category' : 'Choose a channel'}</option>
                                                    {channels.map((entry) => (
                                                        <option
                                                            key={entry.id}
                                                            value={entry.id}
                                                        >
                                                            {`${entry.name}${entry.private ? ' (private)' : ''}${entry.category ? ` · ${entry.category}` : ''}`}
                                                        </option>
                                                    ))}
                                                </select>
                                            </label>
                                        )}
                                        {needsName && (
                                            <label htmlFor='admin-name'>{input.action === 'team_rename' ? 'New team URL name' : 'New URL name for the current Town Square'}
                                                <input
                                                    id='admin-name'
                                                    required={true}
                                                    autoComplete='off'
                                                    value={input.name}
                                                    onChange={(event) => changeInput({name: event.target.value})}
                                                />
                                                <small className='admin-muted'>
                                                    {input.action === 'team_rename' ? `Current URL name: ${team?.url_name || 'unknown'}` : `Current Town Square: ${townSquare ? `${townSquare.name} (URL name: ${townSquare.url_name || 'town-square'})` : 'none found'}`}
                                                </small>
                                            </label>
                                        )}
                                        {postSearch && (
                                            <label htmlFor='admin-pattern'>{'Regular expression'}
                                                <input
                                                    id='admin-pattern'
                                                    required={true}
                                                    maxLength={1000}
                                                    autoComplete='off'
                                                    spellCheck={false}
                                                    placeholder='(?i)exam(ple)?'
                                                    value={searchPattern}
                                                    onChange={(event) => {
                                                        setSearchPattern(event.target.value);
                                                        changeInput({});
                                                    }}
                                                />
                                                <small className='admin-muted'>{'Go RE2 syntax. Prefix with (?i) to ignore case. System messages are skipped.'}</small>
                                            </label>
                                        )}
                                        {account && ['email', 'username', 'first_name', 'last_name'].map((field) => (
                                            <label
                                                key={field}
                                                htmlFor={`admin-${field}`}
                                            >{({email: 'Email', username: 'Mattermost username', first_name: 'First name', last_name: 'Last name'})[field]}
                                                <input
                                                    id={`admin-${field}`}
                                                    type={field === 'email' ? 'email' : 'text'}
                                                    required={true}
                                                    autoComplete='off'
                                                    value={input[field]}
                                                    onChange={(event) => changeInput({[field]: event.target.value})}
                                                />
                                            </label>
                                        ))}
                                        {needsUser && (
                                            <label htmlFor='admin-username'>{'Mattermost username'}
                                                <input
                                                    id='admin-username'
                                                    required={true}
                                                    autoComplete='off'
                                                    value={input.username}
                                                    onChange={(event) => changeInput({username: event.target.value})}
                                                />
                                            </label>
                                        )}
                                    </div>
                                    {postSearch && (
                                        <div className='admin-fields'>
                                            <label
                                                htmlFor='admin-search-teams'
                                                className='admin-select'
                                            >{'All public channels in teams'}
                                                <TeamsInput
                                                    id='admin-search-teams'
                                                    isMulti={true}
                                                    placeholder='Type a team name'
                                                    styles={selectStyles}
                                                    teams={searchTeams}
                                                    onChange={(value) => {
                                                        setSearchTeams(value || []);
                                                        changeInput({});
                                                    }}
                                                />
                                            </label>
                                            <label
                                                htmlFor='admin-search-channels'
                                                className='admin-select'
                                            >{'Channels'}
                                                <ChannelsInput
                                                    id='admin-search-channels'
                                                    isMulti={true}
                                                    placeholder='Type a channel name'
                                                    styles={selectStyles}
                                                    channels={searchChannels}
                                                    onChange={(value) => {
                                                        setSearchChannels(value || []);
                                                        changeInput({});
                                                    }}
                                                />
                                                <small className='admin-muted'>{'Searches public and private channels in every team, including channels you are not a member of.'}</small>
                                            </label>
                                        </div>
                                    )}
                                    {input.action.startsWith('default_') && (
                                        <details className='admin-defaults'>
                                            <summary>{'Current default channels'}</summary>
                                            <ul>{options.channels.filter((entry) => entry.is_default || entry.built_in).map((entry) => (
                                                <li key={entry.id}>{`${entry.name}${entry.built_in ? ' (built in)' : ''} — ${entry.category || 'Channels'}`}</li>
                                            ))}</ul>
                                        </details>
                                    )}
                                    {!permitted && !loading && <p className='admin-notice'>{options.system_admin ? 'Only team admins can run this action for the selected team.' : 'Only system admins can run this action.'}</p>}
                                    {digestClear ? (
                                        <div className='admin-confirm'>
                                            <label className='admin-check'>
                                                <input
                                                    type='checkbox'
                                                    checked={confirmed}
                                                    onChange={(event) => setConfirmed(event.target.checked)}
                                                />
                                                {'I understand the next daily and weekly digests for all teams will reconsider posts within the configured initial look-back periods. Pending work will not be removed.'}
                                            </label>
                                            <div className='admin-footer'>
                                                <span className='admin-muted'>{previewNotice}</span>
                                                <button
                                                    className='admin-primary'
                                                    type='button'
                                                    disabled={!confirmed || !permitted || loading || Boolean(busy)}
                                                    onClick={clearDigestCoverage}
                                                >{'Clear coverage'}</button>
                                            </div>
                                        </div>
                                    ) : (
                                        <div className='admin-footer'>
                                            <span className='admin-muted'>{previewNotice}</span>
                                            <button
                                                className='admin-primary'
                                                type='submit'
                                                disabled={!permitted || loading || Boolean(busy) || searchScopeEmpty}
                                            >{submitLabel}</button>
                                        </div>
                                    )}
                                </fieldset>
                            </form>
                            {error && (
                                <p
                                    className='admin-error'
                                    role='alert'
                                >{error}</p>
                            )}
                            {busy === 'applying' && (
                                <p
                                    className='admin-notice'
                                    role='status'
                                >{'Applying reviewed changes… Do not submit the action again.'}</p>
                            )}
                            {busy === 'publishing' && (
                                <p
                                    className='admin-notice'
                                    role='status'
                                >{'Publishing test digest… Do not submit again.'}</p>
                            )}
                            {busy === 'clearing' && (
                                <p
                                    className='admin-notice'
                                    role='status'
                                >{'Resetting digest coverage… Do not submit again.'}</p>
                            )}
                            {result && (
                                <section
                                    className='admin-panel'
                                    aria-label='Action result'
                                >
                                    <h2
                                        ref={resultHeading}
                                        tabIndex={-1}
                                    >{resultTitle}</h2>
                                    <p role='status'>{result.message}</p>
                                    {!result.digest && <p className='admin-muted'>{`${result.completed} completed · ${result.queued} queued · ${result.failed} failed`}</p>}
                                </section>
                            )}
                            {accountDetails && (
                                <section
                                    className='admin-panel'
                                    aria-label='Keycloak account details'
                                >
                                    <h2>{'Account details'}</h2>
                                    <dl>
                                        <dt>{'Mattermost username'}</dt>
                                        <dd>{accountDetails.username}</dd>
                                        <dt>{'Authentication service'}</dt>
                                        <dd>{accountDetails.auth_service}</dd>
                                        <dt>{'Keycloak username'}</dt>
                                        <dd>{accountDetails.keycloak.username}</dd>
                                        <dt>{'Keycloak email'}</dt>
                                        <dd>{accountDetails.keycloak.email}</dd>
                                        <dt>{'Name'}</dt>
                                        <dd>{[accountDetails.keycloak.first_name, accountDetails.keycloak.last_name].filter(Boolean).join(' ')}</dd>
                                    </dl>
                                </section>
                            )}
                            {searchResults && (
                                <section
                                    className='admin-panel'
                                    aria-label='Search results'
                                >
                                    <h2
                                        ref={resultHeading}
                                        tabIndex={-1}
                                    >{`${searchResults.results.length} matching ${searchResults.results.length === 1 ? 'post' : 'posts'}`}</h2>
                                    <p className='admin-muted'>{`Searched ${searchResults.channels} ${searchResults.channels === 1 ? 'channel' : 'channels'}. Newest first.`}</p>
                                    {searchResults.truncated && <p className='admin-notice'>{`Showing the ${searchResults.limit} newest matches; older matches may exist. Narrow the pattern or scope to see them.`}</p>}
                                    {searchResults.timed_out && <p className='admin-notice'>{'The search timed out. Results are incomplete.'}</p>}
                                    {searchResults.results.map((entry) => (
                                        <article key={entry.id}>
                                            <h3>
                                                <a
                                                    href={entry.permalink}
                                                    target='_blank'
                                                    rel='noopener noreferrer'
                                                >{`${entry.team} · ${entry.channel}`}</a>
                                                <small>{` @${entry.username || entry.user_id} · ${new Date(entry.create_at).toLocaleString()}`}</small>
                                            </h3>
                                            <pre className='admin-digest-part'>{entry.message}</pre>
                                        </article>
                                    ))}
                                </section>
                            )}
                            {digestPreview && (
                                <section
                                    className='admin-panel'
                                    aria-label='Test digest preview'
                                >
                                    <h2>{'Test digest preview'}</h2>
                                    <p>{`Destination channel: ${digestPreview.channel_name || digestPreview.channel_id}. Scheduled coverage will not change.`}</p>
                                    {digestPreview.parts.length === 0 && <p role='status'>{'No digest items to publish.'}</p>}
                                    {digestPreview.parts.map((part, index) => (
                                        <pre
                                            className='admin-digest-part'
                                            key={index}
                                        >{part}</pre>
                                    ))}
                                    <section aria-label='Posts not included by Mistral'>
                                        <h3>{`Posts not included by Mistral (${digestPreview.excluded.length})`}</h3>
                                        {digestPreview.excluded.length === 0 ? (
                                            <p>{'Mistral included every candidate post.'}</p>
                                        ) : digestPreview.excluded.map((candidate) => (
                                            <article key={candidate.id}>
                                                <h4>{`${candidate.verdict === 'outdated' ? 'Outdated' : 'Irrelevant'} · ${candidate.id}`}</h4>
                                                {candidate.title && <p><strong>{candidate.title}</strong></p>}
                                                {candidate.text && <p>{candidate.text}</p>}
                                                {candidate.context && <p>{candidate.context}</p>}
                                                {(candidate.messages || []).map((message) => (
                                                    <blockquote key={message.id}>
                                                        <p>{message.new ? 'New post or update' : 'Thread context'}</p>
                                                        <p>{message.text}</p>
                                                    </blockquote>
                                                ))}
                                            </article>
                                        ))}
                                    </section>
                                    {digestDelivery === 'publish' && digestPreview.parts.length > 0 && (
                                        <div className='admin-confirm'>
                                            <label className='admin-check'>
                                                <input
                                                    type='checkbox'
                                                    checked={confirmed}
                                                    disabled={now >= digestPreview.expires_at}
                                                    onChange={(event) => setConfirmed(event.target.checked)}
                                                />
                                                {'I reviewed this test digest and want to publish it to the configured channel.'}
                                            </label>
                                            <div className='admin-footer'>
                                                <span className='admin-muted'>{now >= digestPreview.expires_at ? 'Preview expired. Generate a new preview.' : 'The preview expires in five minutes.'}</span>
                                                <button
                                                    className='admin-primary'
                                                    type='button'
                                                    disabled={!confirmed || now >= digestPreview.expires_at || Boolean(busy)}
                                                    onClick={publishDigest}
                                                >{'Publish test digest'}</button>
                                            </div>
                                        </div>
                                    )}
                                </section>
                            )}
                            {preview && (
                                <section
                                    className='admin-panel'
                                    aria-label='Change preview'
                                >
                                    <div className='admin-preview-header'>
                                        <h2
                                            ref={resultHeading}
                                            tabIndex={-1}
                                        >{`${preview.changes.length} proposed ${preview.changes.length === 1 ? 'change' : 'changes'}`}</h2>
                                        <span className='admin-badge'>{'Nothing applied yet'}</span>
                                    </div>
                                    <p>{preview.summary}</p>
                                    {preview.warnings.length > 0 && <ul className='admin-notice'>{preview.warnings.map((warning) => <li key={warning}>{warning}</li>)}</ul>}
                                    {preview.changes.length === 0 && <p role='status'>{'Everything in this selection is already up to date.'}</p>}
                                    {preview.changes.length > 0 && (
                                        <React.Fragment>
                                            <label htmlFor='admin-search'>{'Filter proposed changes'}
                                                <input
                                                    id='admin-search'
                                                    type='search'
                                                    value={search}
                                                    placeholder='Username, channel, or category'
                                                    onChange={(event) => {
                                                        setSearch(event.target.value);
                                                        setPage(0);
                                                    }}
                                                />
                                            </label>
                                            <div className='admin-table-wrap'>
                                                <table>
                                                    <thead><tr><th scope='col'>{'User / channel'}</th><th scope='col'>{'Before'}</th><th scope='col'>{'After'}</th></tr></thead>
                                                    <tbody>{changes.slice(page * pageSize, (page + 1) * pageSize).map((entry) => (
                                                        <tr key={`${entry.kind}:${entry.user_id || ''}:${entry.channel_id || ''}:${entry.channel || ''}`}>
                                                            <td><strong>{entry.username ? `@${entry.username}` : entry.channel || 'Account'}</strong>{entry.username && entry.channel && <small>{entry.channel}</small>}</td>
                                                            <td>{entry.before}</td><td>{entry.after}</td>
                                                        </tr>
                                                    ))}</tbody>
                                                </table>
                                                {changes.length === 0 && <p>{'No matching changes.'}</p>}
                                            </div>
                                            {pages > 1 && (
                                                <div className='admin-pagination'>
                                                    <button
                                                        type='button'
                                                        disabled={page === 0}
                                                        onClick={() => setPage(page - 1)}
                                                    >{'Previous'}</button>
                                                    <span>{`Page ${page + 1} of ${pages} · ${changes.length} matches`}</span>
                                                    <button
                                                        type='button'
                                                        disabled={page + 1 >= pages}
                                                        onClick={() => setPage(page + 1)}
                                                    >{'Next'}</button>
                                                </div>
                                            )}
                                            <div className='admin-confirm'>
                                                {account && (
                                                    <label htmlFor='admin-password'>
                                                        {'Temporary password'}
                                                        <input
                                                            id='admin-password'
                                                            type='password'
                                                            autoComplete='new-password'
                                                            value={password}
                                                            onChange={(event) => setPassword(event.target.value)}
                                                        />
                                                        <small className='admin-muted'>{'Sent only when applying; never included in the preview.'}</small>
                                                    </label>
                                                )}
                                                <label className='admin-check'>
                                                    <input
                                                        type='checkbox'
                                                        checked={confirmed}
                                                        disabled={Boolean(expired)}
                                                        onChange={(event) => setConfirmed(event.target.checked)}
                                                    />
                                                    {`I reviewed ${preview.changes.length} proposed ${preview.changes.length === 1 ? 'change' : 'changes'} and the warnings above.`}
                                                </label>
                                                <div className='admin-footer'>
                                                    <span className='admin-muted'>{expired ? 'Preview expired. Generate a new preview.' : 'Expires in five minutes. State is checked again before applying.'}</span>
                                                    <button
                                                        className='admin-primary'
                                                        type='button'
                                                        disabled={!confirmed || Boolean(expired) || Boolean(busy) || (account && !password.trim())}
                                                        onClick={execute}
                                                    >{account ? 'Create account' : 'Apply reviewed changes'}</button>
                                                </div>
                                            </div>
                                        </React.Fragment>
                                    )}
                                </section>
                            )}
                            {!preview && !result && !accountDetails && !searchResults && !digestPreview && !busy && <p className='admin-empty'>{emptyMessage}</p>}
                        </div>
                    </div>
                )}
            </div>
        </main>
    );
}

AdminPage.propTypes = {siteURL: PropTypes.string, currentUserID: PropTypes.string, systemAdmin: PropTypes.bool};

export default connect((state) => ({
    siteURL: state.entities.general.config.SiteURL || '',
    currentUserID: state.entities.users.currentUserId,
    systemAdmin: isCurrentUserSystemAdmin(state),
}))(AdminPage);
