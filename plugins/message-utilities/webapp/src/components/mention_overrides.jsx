import React, {useEffect, useState} from 'react';
import PropTypes from 'prop-types';

import ChannelsInput from '../../../../../webapp/src/shared/components/admin_settings/inputs/channels_input';

import AddTeam, {ModeSelect, teamName} from './add_team';
import {styles, useAllTeams, useClient} from './team_state';

const exemptOptions = [
    {value: 'none', label: 'No one is exempt'},
    {value: 'channel_admin', label: 'Channel admins and above'},
    {value: 'team_admin', label: 'Team admins and above'},
    {value: 'system_admin', label: 'System admins only'},
];

const indexByID = (list) => Object.fromEntries(list.map((channel) => [channel.id, channel]));

const loadChannels = (client, channelIDs) => Promise.all(channelIDs.map(async (channelID) => {
    try {
        return await client.getChannel(channelID);
    } catch {
        return {id: channelID, display_name: channelID};
    }
}));

export default function MentionOverrides({id, value, onChange, config, disabled, setByEnv}) {
    const client = useClient(config);
    const {teams, loading, error} = useAllTeams(client);
    const [channels, setChannels] = useState({});
    const [notice, setNotice] = useState('');
    const entries = Array.isArray(value) ? value : [];
    const locked = disabled || setByEnv;

    const remember = (loaded) => setChannels((previous) => ({...previous, ...indexByID(loaded)}));

    // Hydrate channel IDs for display.
    const ids = entries.flatMap((entry) => entry.channel_ids || []);
    const missing = ids.filter((channelID) => !channels[channelID]).join(',');
    useEffect(() => {
        let cancelled = false;
        if (missing) {
            loadChannels(client, missing.split(',')).then((loaded) => !cancelled && remember(loaded));
        }
        return () => {
            cancelled = true;
        };
    }, [client, missing]);

    const add = (teamID) => {
        onChange(id, [...entries, {team_id: teamID, include_default_channels: false, channel_ids: [], exempt: 'none', mode: 'reject'}]);
    };

    const update = (index, change) => {
        onChange(id, entries.map((entry, i) => (i === index ? {...entry, ...change} : entry)));
    };

    const select = (team, index, selected) => {
        const chosen = (Array.isArray(selected) ? selected : []).filter((channel) => channel && typeof channel === 'object');
        const used = new Set(entries.flatMap((entry, i) => (i === index ? [] : entry.channel_ids || [])));
        const valid = chosen.filter((channel) => (!channel.team_id || channel.team_id === team.id) && !used.has(channel.id));
        setNotice(valid.length === chosen.length ? '' : `Only channels in ${team.display_name} that are not in another selection can be added.`);
        remember(valid);
        update(index, {channel_ids: valid.map((channel) => channel.id)});
    };

    return (
        <div>
            <p style={styles.muted}>
                {'Channel selections override size limits. A channel can appear in only one selection. Explicit channels take precedence over default channels.'}
            </p>
            {error && <div style={styles.error}>{error}</div>}
            {notice && <div style={styles.error}>{notice}</div>}
            <table style={styles.table}>
                <thead>
                    <tr>
                        <th style={styles.cell}>{'Team'}</th>
                        <th style={styles.cell}>{'Channels'}</th>
                        <th style={styles.cell}>{'Default channels'}</th>
                        <th style={styles.cell}>{'Exempt'}</th>
                        <th style={styles.cell}>{'Action'}</th>
                        <th style={styles.cell}/>
                    </tr>
                </thead>
                <tbody>
                    {entries.map((entry, index) => {
                        const team = {id: entry.team_id, display_name: teamName(teams, entry.team_id)};
                        const first = entries.findIndex((item) => item.team_id === team.id) === index;
                        const selection = entries.slice(0, index + 1).filter((item) => item.team_id === team.id).length;
                        return (
                            <tr
                                key={`${team.id}-${selection}`}
                                style={styles.overridden}
                            >
                                <td style={styles.cell}>
                                    {team.display_name}
                                    <span style={styles.badge}>{`Selection ${selection}`}</span>
                                </td>
                                <td style={{...styles.cell, minWidth: 260}}>
                                    <ChannelsInput
                                        isMulti={true}
                                        placeholder={'Search channels'}
                                        channels={(entry?.channel_ids || []).map((channelID) => ({team_display_name: team.display_name, ...(channels[channelID] || {id: channelID, display_name: channelID})}))}
                                        onChange={(selected) => !locked && select(team, index, selected)}
                                    />
                                </td>
                                <td style={styles.cell}>
                                    {first && <label>
                                        <input
                                            type='checkbox'
                                            disabled={locked}
                                            checked={Boolean(entry?.include_default_channels)}
                                            onChange={(event) => update(index, {include_default_channels: event.target.checked})}
                                        />
                                        {' Include default channels'}
                                    </label>}
                                </td>
                                <td style={styles.cell}>
                                    <select
                                        disabled={locked}
                                        aria-label={`Exempt roles for ${team.display_name} selection ${selection}`}
                                        value={entry?.exempt || 'none'}
                                        onChange={(event) => update(index, {exempt: event.target.value})}
                                    >
                                        {exemptOptions.map((option) => (
                                            <option
                                                key={option.value}
                                                value={option.value}
                                            >{option.label}</option>
                                        ))}
                                    </select>
                                </td>
                                <td style={styles.cell}>
                                    <ModeSelect
                                        label={`Action for ${team.display_name} selection ${selection}`}
                                        value={entry?.mode}
                                        disabled={locked}
                                        allow={true}
                                        onChange={(mode) => update(index, {mode})}
                                    />
                                </td>
                                <td style={styles.cell}>
                                    <button
                                        type='button'
                                        className='btn btn-link'
                                        disabled={locked}
                                        onClick={() => onChange(id, entries.filter((item, i) => i !== index))}
                                    >{'Remove'}</button>
                                    <button
                                        type='button'
                                        className='btn btn-link'
                                        disabled={locked}
                                        onClick={() => add(team.id)}
                                    >{'Add selection'}</button>
                                </td>
                            </tr>
                        );
                    })}
                </tbody>
            </table>
            {!loading && (
                <AddTeam
                    teams={teams}
                    listed={entries.map((entry) => entry.team_id)}
                    disabled={locked}
                    onAdd={add}
                />
            )}
        </div>
    );
}

MentionOverrides.propTypes = {
    id: PropTypes.string.isRequired,
    value: PropTypes.any,
    onChange: PropTypes.func.isRequired,
    config: PropTypes.object,
    disabled: PropTypes.bool,
    setByEnv: PropTypes.bool,
};
