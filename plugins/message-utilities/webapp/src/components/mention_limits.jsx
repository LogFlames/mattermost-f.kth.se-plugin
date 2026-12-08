import React from 'react';
import PropTypes from 'prop-types';

import AddTeam, {ModeSelect, teamName} from './add_team';
import {styles, useAllTeams, useClient} from './team_state';

const levels = [
    {key: 'user', label: 'Users', builtin: 30},
    {key: 'channel_admin', label: 'Channel admins', builtin: 100},
    {key: 'team_admin', label: 'Team admins', builtin: 100},
    {key: 'sys_admin', label: 'System admins', builtin: -1},
];
const kinds = [{key: 'public', label: 'Public'}, {key: 'private', label: 'Private'}];

const isSet = (value) => typeof value === 'number';

export const hasOverride = (entry) => Boolean(entry?.mode) || kinds.some(({key}) => levels.some((level) => isSet(entry?.[key]?.[level.key])));

// prune drops blank values; a listed team stays listed even when empty.
function prune(entry) {
    const result = {};
    if (entry?.mode) {
        result.mode = entry.mode;
    }
    for (const {key} of kinds) {
        const values = {};
        for (const level of levels) {
            if (isSet(entry?.[key]?.[level.key])) {
                values[level.key] = entry[key][level.key];
            }
        }
        if (Object.keys(values).length) {
            result[key] = values;
        }
    }
    return result;
}

// withValue returns values with one level set, or removed when number is null.
function withValue(values, level, number) {
    const result = {...values};
    if (number === null) {
        delete result[level];
    } else {
        result[level] = number;
    }
    return result;
}

const inherited = (defaults, kind, level) => (isSet(defaults?.[kind]?.[level.key]) ? defaults[kind][level.key] : level.builtin);

function LimitRow({label, header, entry, kind, placeholders, disabled, highlight, onChange}) {
    return (
        <tr style={highlight ? styles.overridden : null}>
            <td style={styles.cell}>{kind.key === 'public' ? header : ''}</td>
            <td style={styles.cell}>{kind.label}</td>
            {levels.map((level) => (
                <td
                    key={level.key}
                    style={styles.cell}
                >
                    <input
                        type='number'
                        min={-1}
                        style={styles.number}
                        disabled={disabled}
                        aria-label={`${label} ${kind.label} ${level.label}`}
                        placeholder={String(placeholders(kind.key, level))}
                        value={isSet(entry?.[kind.key]?.[level.key]) ? entry[kind.key][level.key] : ''}
                        onChange={(event) => {
                            const text = event.target.value.trim();
                            const number = Number.parseInt(text, 10);
                            onChange(kind.key, level.key, text === '' || Number.isNaN(number) ? null : Math.max(-1, number));
                        }}
                    />
                </td>
            ))}
        </tr>
    );
}

LimitRow.propTypes = {
    label: PropTypes.string.isRequired,
    header: PropTypes.node,
    entry: PropTypes.object,
    kind: PropTypes.object.isRequired,
    placeholders: PropTypes.func.isRequired,
    disabled: PropTypes.bool,
    highlight: PropTypes.bool,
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
    const setDefault = (kind, level, number) => emit({...defaults, [kind]: withValue(defaults[kind], level, number)}, overrides);
    const setDefaultMode = (mode) => emit({...defaults, mode}, overrides);
    const setTeam = (teamID) => (kind, level, number) => emit(defaults, {...overrides, [teamID]: prune({...overrides[teamID], [kind]: withValue(overrides[teamID]?.[kind], level, number)})});
    const setTeamMode = (teamID) => (mode) => emit(defaults, {...overrides, [teamID]: prune({...overrides[teamID], mode})});
    const remove = (teamID) => {
        const nextTeams = {...overrides};
        delete nextTeams[teamID];
        emit(defaults, nextTeams);
    };

    return (
        <div>
            <p style={styles.muted}>
                {'Blank fields inherit the default. -1 means unrestricted. A role may always use the limit of any lower role. Teams not listed use the defaults.'}
            </p>
            {error && <div style={styles.error}>{error}</div>}
            <table style={styles.table}>
                <thead>
                    <tr>
                        <th style={styles.cell}>{'Configuration'}</th>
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
                    {kinds.map((kind) => (
                        <LimitRow
                            key={`default-${kind.key}`}
                            label={'Default'}
                            header={
                                <div>
                                    <strong>{'Default (all other teams)'}</strong>
                                    <div>
                                        <ModeSelect
                                            label='Default action'
                                            value={defaults.mode}
                                            disabled={locked}
                                            onChange={setDefaultMode}
                                        />
                                    </div>
                                </div>
                            }
                            entry={defaults}
                            kind={kind}
                            placeholders={(kindKey, level) => level.builtin}
                            disabled={locked}
                            onChange={setDefault}
                        />
                    ))}
                    {listed.map((teamID) => {
                        const name = teamName(teams, teamID);
                        return kinds.map((kind) => (
                            <LimitRow
                                key={`${teamID}-${kind.key}`}
                                label={name}
                                highlight={true}
                                header={
                                    <div>
                                        <strong>{name}</strong>
                                        <span style={styles.badge}>{hasOverride(overrides[teamID]) ? 'Override' : 'Same as default'}</span>
                                        <div>
                                            <ModeSelect
                                                label={`${name} action`}
                                                value={overrides[teamID]?.mode}
                                                inheritLabel='Default action'
                                                disabled={locked}
                                                onChange={setTeamMode(teamID)}
                                            />
                                            <button
                                                type='button'
                                                className='btn btn-link'
                                                disabled={locked}
                                                aria-label={`Remove ${name}`}
                                                onClick={() => remove(teamID)}
                                            >{'Remove'}</button>
                                        </div>
                                    </div>
                                }
                                entry={overrides[teamID]}
                                kind={kind}
                                placeholders={(kindKey, level) => inherited(defaults, kindKey, level)}
                                disabled={locked}
                                onChange={setTeam(teamID)}
                            />
                        ));
                    })}
                </tbody>
            </table>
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
