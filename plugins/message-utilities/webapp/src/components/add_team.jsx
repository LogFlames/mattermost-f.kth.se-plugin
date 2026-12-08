import React, {useState} from 'react';
import PropTypes from 'prop-types';

export const modeOptions = [
    {value: 'reject', label: 'Reject'},
    {value: 'suggest', label: 'Reject and suggest /at-channel'},
    {value: 'lock', label: 'Allow but lock thread'},
];

export const teamName = (teams, teamID) => teams.find((team) => team.id === teamID)?.display_name || `Unknown team (${teamID})`;

export function ModeSelect({label, value, onChange, disabled, inheritLabel, allow}) {
    return (
        <select
            disabled={disabled}
            aria-label={label}
            value={value || (inheritLabel ? '' : 'reject')}
            onChange={(event) => onChange(event.target.value)}
        >
            {inheritLabel && <option value=''>{inheritLabel}</option>}
            {allow && <option value='allow'>{'Allow'}</option>}
            {modeOptions.map((option) => (
                <option
                    key={option.value}
                    value={option.value}
                >{option.label}</option>
            ))}
        </select>
    );
}

ModeSelect.propTypes = {
    label: PropTypes.string.isRequired,
    value: PropTypes.string,
    onChange: PropTypes.func.isRequired,
    disabled: PropTypes.bool,
    inheritLabel: PropTypes.string,
    allow: PropTypes.bool,
};

// AddTeam offers only teams that are not listed yet.
export default function AddTeam({teams, listed, disabled, onAdd}) {
    const [selected, setSelected] = useState('');
    const available = teams.filter((team) => !listed.includes(team.id));
    const value = available.some((team) => team.id === selected) ? selected : '';
    return (
        <div style={{marginTop: 12}}>
            <select
                aria-label='Team to add'
                disabled={disabled || available.length === 0}
                value={value}
                onChange={(event) => setSelected(event.target.value)}
            >
                <option value=''>{available.length ? 'Select a team…' : 'All teams are listed'}</option>
                {available.map((team) => (
                    <option
                        key={team.id}
                        value={team.id}
                    >{team.display_name}</option>
                ))}
            </select>
            <button
                type='button'
                className='btn btn-tertiary'
                style={{marginLeft: 8}}
                disabled={disabled || !value}
                onClick={() => {
                    onAdd(value);
                    setSelected('');
                }}
            >{'Add team'}</button>
        </div>
    );
}

AddTeam.propTypes = {
    teams: PropTypes.array.isRequired,
    listed: PropTypes.array.isRequired,
    disabled: PropTypes.bool,
    onAdd: PropTypes.func.isRequired,
};
