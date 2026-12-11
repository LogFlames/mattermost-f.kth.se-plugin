import React from 'react';
import PropTypes from 'prop-types';

function renderTeam(team, renderChannel) {
    return (
        <details
            key={team.id}
            style={styles.team}
            aria-label={`Team: ${team.name}`}
        >
            <summary
                style={styles.teamHeading}
                className='fkth-channel-team-heading'
            >
                {team.name}
            </summary>
            {Array.from(team.categories).sort(([a], [b]) => a.localeCompare(b)).map(([category, entries]) => (
                <div
                    key={category}
                    style={styles.category}
                >
                    <strong>{category}</strong>
                    <ul style={styles.list}>{entries.sort((a, b) => a.display_name.localeCompare(b.display_name)).map(renderChannel)}</ul>
                </div>
            ))}
        </details>
    );
}

export default function ChannelHierarchy({channels, renderChannel}) {
    const teams = new Map();
    for (const channel of channels) {
        if (!teams.has(channel.team_id)) {
            teams.set(channel.team_id, {id: channel.team_id, name: channel.team_display_name, categories: new Map()});
        }
        const team = teams.get(channel.team_id);
        const category = channel.default_category_name || 'Channels';
        if (!team.categories.has(category)) {
            team.categories.set(category, []);
        }
        team.categories.get(category).push(channel);
    }
    return (
        <>
            <style>
                {'.fkth-channel-team-heading::marker {content: "";} .fkth-channel-team-heading::-webkit-details-marker {display: none;}'}
            </style>
            {Array.from(teams.values()).sort((a, b) => a.name.localeCompare(b.name)).map((team) => renderTeam(team, renderChannel))}
        </>
    );
}

ChannelHierarchy.propTypes = {
    channels: PropTypes.array.isRequired,
    renderChannel: PropTypes.func.isRequired,
};

const styles = {
    team: {border: '1px solid #ddd', borderRadius: 4, margin: '16px 0', overflowWrap: 'anywhere'},
    teamHeading: {display: 'block', margin: 0, padding: '12px 16px 12px 28px', background: 'rgba(0, 0, 0, .03)', fontWeight: 600, cursor: 'pointer'},
    category: {margin: '16px 16px 12px', paddingLeft: 12, borderLeft: '2px solid #ddd'},
    list: {listStyle: 'none', padding: 0, margin: '4px 0 0'},
};
