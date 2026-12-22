import React from 'react';
import PropTypes from 'prop-types';

import AddTeam, {teamName} from './add_team';
import {styles, useAllTeams, useClient} from './team_state';

const levels = [
    {key: 'user', label: 'Users'},
    {key: 'channel_admin', label: 'Channel admins'},
    {key: 'team_admin', label: 'Team admins'},
    {key: 'sys_admin', label: 'System admins'},
];
const kinds = [{key: 'public', label: 'Public'}, {key: 'private', label: 'Private'}];
const actions = [{key: 'require_lock', label: 'Require lock'}, {key: 'deny', label: 'Deny'}];
const isSet = (value) => typeof value === 'number';

function builtin(action, kind, level) {
    if (action === 'require_lock') {
        return [30, 100, 100, -1][level];
    }
    if (level !== 0) {
        return -1;
    }
    return kind === 'private' ? 100 : 30;
}

function configured(entry, action, kind, level) {
    return entry?.[action]?.[kind]?.[level];
}

function inherited(defaults, action, kind, level) {
    const value = configured(defaults, action, kind, levels[level].key);
    return isSet(value) ? value : builtin(action, kind, level);
}

function prune(entry) {
    const result = {};
    for (const action of actions) {
        const row = {};
        for (const kind of kinds) {
            const values = {};
            for (const level of levels) {
                const value = configured(entry, action.key, kind.key, level.key);
                if (isSet(value)) {
                    values[level.key] = value;
                }
            }
            if (Object.keys(values).length) {
                row[kind.key] = values;
            }
        }
        if (Object.keys(row).length) {
            result[action.key] = row;
        }
    }
    if (typeof entry?.auto_unfollow === 'boolean') {
        result.auto_unfollow = entry.auto_unfollow;
    }
    return result;
}

function isInverted(entry, defaults) {
    return kinds.some((kind) => levels.some((level, index) => {
        const resolve = (action) => {
            const own = configured(entry, action, kind.key, level.key);
            return isSet(own) ? own : inherited(defaults, action, kind.key, index);
        };
        const allow = resolve('require_lock');
        const deny = resolve('deny');
        return deny !== -1 && (allow === -1 || allow > deny);
    }));
}

function LimitRow({action, kind, label, entry, defaults, disabled, onChange}) {
    return (
        <tr>
            <td style={styles.cell}>{action.label}</td>
            <td style={styles.cell}>{kind.label}</td>
            {levels.map((level, index) => (
                <td
                    key={level.key}
                    style={styles.cell}
                >
                    <input
                        type='number'
                        min={-1}
                        style={styles.number}
                        disabled={disabled}
                        aria-label={`${label} ${action.label} ${kind.label} ${level.label}`}
                        placeholder={String(inherited(defaults, action.key, kind.key, index))}
                        value={isSet(configured(entry, action.key, kind.key, level.key)) ? configured(entry, action.key, kind.key, level.key) : ''}
                        onChange={(event) => {
                            const text = event.target.value.trim();
                            const number = Number.parseInt(text, 10);
                            onChange(action.key, kind.key, level.key, text === '' || Number.isNaN(number) ? null : Math.max(-1, number));
                        }}
                    />
                </td>
            ))}
        </tr>
    );
}

LimitRow.propTypes = {
    action: PropTypes.object.isRequired,
    kind: PropTypes.object.isRequired,
    label: PropTypes.string.isRequired,
    entry: PropTypes.object,
    defaults: PropTypes.object.isRequired,
    disabled: PropTypes.bool,
    onChange: PropTypes.func.isRequired,
};

export default function MentionLimits({id, value, onChange, config, disabled, setByEnv}) {
    const client = useClient(config);
    const {teams, loading, error} = useAllTeams(client);
    const current = value && typeof value === 'object' && !Array.isArray(value) ? value : {};
    const defaults = current.defaults || {};
    const overrides = current.teams || {};
    const listed = Object.keys(overrides);
    const locked = disabled || setByEnv;
    const emit = (nextDefaults, nextTeams) => onChange(id, {defaults: prune(nextDefaults), teams: nextTeams});
    const update = (teamID, patch) => {
        if (teamID === null) {
            emit({...defaults, ...patch}, overrides);
        } else {
            const nextTeams = {...overrides};
            const nextEntry = prune({...overrides[teamID], ...patch});
            if (Object.keys(nextEntry).length) {
                nextTeams[teamID] = nextEntry;
            } else {
                delete nextTeams[teamID];
            }
            emit(defaults, nextTeams);
        }
    };
    const setLimit = (teamID, action, kind, level, number) => {
        const entry = teamID === null ? defaults : overrides[teamID];
        const values = {...entry?.[action]?.[kind]};
        if (number === null) {
            delete values[level];
        } else {
            values[level] = number;
        }
        update(teamID, {[action]: {...entry?.[action], [kind]: values}});
    };
    const remove = (teamID) => {
        const nextTeams = {...overrides};
        delete nextTeams[teamID];
        emit(defaults, nextTeams);
    };
    const rows = (teamID) => {
        const entry = teamID === null ? defaults : overrides[teamID];
        const label = teamID === null ? 'Default' : teamName(teams, teamID);
        const invalid = isInverted(entry, teamID === null ? {} : defaults);
        return (
            <section key={teamID || 'default'}>
                <h4>{label}</h4>
                {teamID !== null && (
                    <button
                        type='button'
                        className='btn btn-link'
                        disabled={locked}
                        aria-label={`Remove ${label}`}
                        onClick={() => remove(teamID)}
                    >{'Remove'}</button>
                )}
                <table style={styles.table}>
                    <thead>
                        <tr>
                            <th style={styles.cell}>{'Rule'}</th>
                            <th style={styles.cell}>{'Channels'}</th>
                            {levels.map((level) => (
                                <th
                                    key={level.key}
                                    style={styles.cell}
                                >{level.label}</th>
                            ))}
                        </tr>
                    </thead>
                    <tbody>
                        {actions.flatMap((action) => kinds.map((kind) => (
                            <LimitRow
                                key={`${action.key}-${kind.key}`}
                                action={action}
                                kind={kind}
                                label={label}
                                entry={entry}
                                defaults={teamID === null ? {} : defaults}
                                disabled={locked}
                                onChange={(actionKey, kindKey, levelKey, number) => setLimit(teamID, actionKey, kindKey, levelKey, number)}
                            />
                        )))}
                    </tbody>
                </table>
                {invalid && <p style={styles.error}>{'Require-lock must not exceed deny for any role or channel type.'}</p>}
                <label>
                    {'Automatically unfollow on new threads: '}
                    <select
                        aria-label={`${label} automatic unfollow`}
                        disabled={locked}
                        value={typeof entry?.auto_unfollow === 'boolean' ? String(entry.auto_unfollow) : ''}
                        onChange={(event) => update(teamID, {auto_unfollow: event.target.value === '' ? null : event.target.value === 'true'})}
                    >
                        <option value=''>{teamID === null ? 'On (default)' : 'Use default'}</option>
                        <option value='true'>{'On'}</option>
                        <option value='false'>{'Off'}</option>
                    </select>
                </label>
            </section>
        );
    };

    return (
        <div>
            <p style={styles.muted}>
                {'Limits apply only above the specified member count. -1 is unlimited; equal limits leave no review range. Higher roles can use lower-role allowances. Blank team values inherit the defaults.'}
            </p>
            <p style={styles.muted}>
                {'Automatic unfollow uses a plugin-owned system administrator bot. It starts shortly after the root post and cannot prevent every notification or concurrent follow; failures are reported.'}
            </p>
            {error && <div style={styles.error}>{error}</div>}
            {rows(null)}
            {listed.map(rows)}
            {loading ? <p style={styles.muted}>{'Loading teams…'}</p> : (
                <AddTeam
                    teams={teams}
                    listed={listed}
                    disabled={locked}
                    onAdd={(teamID) => emit(defaults, {...overrides, [teamID]: {}})}
                />
            )}
        </div>
    );
}

MentionLimits.propTypes = {
    id: PropTypes.string.isRequired,
    value: PropTypes.any,
    onChange: PropTypes.func.isRequired,
    config: PropTypes.object,
    disabled: PropTypes.bool,
    setByEnv: PropTypes.bool,
};
