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

export default function MentionBlock({id, value, onChange, config, disabled, setByEnv}) {
    const client = useClient(config);
    const {teams, loading, error} = useAllTeams(client);
    const [channels, setChannels] = useState({});
    const [notice, setNotice] = useState('');
    const entries = Array.isArray(value) ? value : [];
    const locked = disabled || setByEnv;
    const entryFor = (teamID) => entries.find((entry) => entry.team_id === teamID);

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

    const update = (team, change) => {
        const next = {team_id: team.id, include_default_channels: false, channel_ids: [], exempt: 'none', mode: 'reject', ...entryFor(team.id), ...change};
        onChange(id, entries.some((entry) => entry.team_id === team.id) ? entries.map((entry) => (entry.team_id === team.id ? next : entry)) : [...entries, next]);
    };

    const select = (team, selected) => {
        const chosen = (Array.isArray(selected) ? selected : []).filter((channel) => channel && typeof channel === 'object');
        const valid = chosen.filter((channel) => !channel.team_id || channel.team_id === team.id);
        setNotice(valid.length === chosen.length ? '' : `Only channels in ${team.display_name} can be blocked there.`);
        remember(valid);
        update(team, {channel_ids: valid.map((channel) => channel.id)});
    };

    const listedTeams = entries.map((entry) => ({id: entry.team_id, display_name: teamName(teams, entry.team_id)}));

    return (
        <div>
            <p style={styles.muted}>
                {'Only listed teams block @channel, @here and @all, and only in the channels selected for them. Add a team to configure it.'}
            </p>
            {error && <div style={styles.error}>{error}</div>}
            {notice && <div style={styles.error}>{notice}</div>}
            <table style={styles.table}>
                <thead>
                    <tr>
                        <th style={styles.cell}>{'Team'}</th>
                        <th style={styles.cell}>{'Blocked channels'}</th>
                        <th style={styles.cell}>{'Default channels'}</th>
                        <th style={styles.cell}>{'Exempt'}</th>
                        <th style={styles.cell}>{'Action'}</th>
                        <th style={styles.cell}/>
                    </tr>
                </thead>
                <tbody>
                    {listedTeams.map((team) => {
                        const entry = entryFor(team.id);
                        return (
                            <tr
                                key={team.id}
                                style={styles.overridden}
                            >
                                <td style={styles.cell}>
                                    {team.display_name}
                                    <span style={styles.badge}>{'Configured'}</span>
                                </td>
                                <td style={{...styles.cell, minWidth: 260}}>
                                    <ChannelsInput
                                        isMulti={true}
                                        placeholder={'Search channels'}
                                        channels={(entry?.channel_ids || []).map((channelID) => ({team_display_name: team.display_name, ...(channels[channelID] || {id: channelID, display_name: channelID})}))}
                                        onChange={(selected) => !locked && select(team, selected)}
                                    />
                                </td>
                                <td style={styles.cell}>
                                    <label>
                                        <input
                                            type='checkbox'
                                            disabled={locked}
                                            checked={Boolean(entry?.include_default_channels)}
                                            onChange={(event) => update(team, {include_default_channels: event.target.checked})}
                                        />
                                        {' Include default channels'}
                                    </label>
                                </td>
                                <td style={styles.cell}>
                                    <select
                                        disabled={locked}
                                        aria-label={`Exempt roles for ${team.display_name}`}
                                        value={entry?.exempt || 'none'}
                                        onChange={(event) => update(team, {exempt: event.target.value})}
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
                                        label={`Action for ${team.display_name}`}
                                        value={entry?.mode}
                                        disabled={locked}
                                        onChange={(mode) => update(team, {mode})}
                                    />
                                </td>
                                <td style={styles.cell}>
                                    <button
                                        type='button'
                                        className='btn btn-link'
                                        disabled={locked}
                                        onClick={() => onChange(id, entries.filter((item) => item.team_id !== team.id))}
                                    >{'Remove'}</button>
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
                    onAdd={(teamID) => update({id: teamID}, {})}
                />
            )}
        </div>
    );
}

MentionBlock.propTypes = {
    id: PropTypes.string.isRequired,
    value: PropTypes.any,
    onChange: PropTypes.func.isRequired,
    config: PropTypes.object,
    disabled: PropTypes.bool,
    setByEnv: PropTypes.bool,
};
