import React from 'react';
import PropTypes from 'prop-types';
import {Client4} from 'mattermost-redux/client';

import manifest from '../../../plugin.json';
import ConfirmModal from '../../../../../webapp/src/shared/components/widgets/confirmation_modal';

function formatUTC(value) {
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) {
        return 'Invalid timestamp';
    }
    return date.toISOString().replace('T', ' ').replace('.000Z', ' UTC').replace('Z', ' UTC');
}

export default class GoogleGroupsSyncOverview extends React.PureComponent {
    static propTypes = {
        config: PropTypes.object.isRequired,
    };

    constructor(props) {
        super(props);
        this.client = Client4;
        this.client.setUrl((props.config.ServiceSettings?.SiteURL || '').replace(/\/$/, ''));
        this.url = `${this.client.getUrl()}/plugins/${manifest.id}/google-groups/syncs`;
        this.removalsUrl = `${this.client.getUrl()}/plugins/${manifest.id}/google-groups/removals`;
        this.state = {syncs: [], removals: [], cycle: '', busy: true, error: '', message: '', selected: null, selectedRemoval: null};
    }

    componentDidMount() {
        this.refresh();
    }

    componentWillUnmount() {
        this.unmounted = true;
    }

    refresh = async () => {
        this.setState({busy: true, error: ''});
        try {
            const result = await this.client.doFetch(this.url, {method: 'get'});
            if (!Array.isArray(result.syncs) || (result.removals != null && !Array.isArray(result.removals)) || typeof result.cycle !== 'string' || !result.cycle) {
                throw new Error('Invalid Google Group sync response. Please retry.');
            }
            if (!this.unmounted) {
                this.setState({syncs: result.syncs, removals: result.removals || [], cycle: result.cycle});
            }
        } catch (error) {
            if (!this.unmounted) {
                this.setState({error: error.message || 'Could not load Google Group syncs. Please retry.'});
            }
        } finally {
            if (!this.unmounted) {
                this.setState({busy: false});
            }
        }
    };

    nextSyncLabel = (sync) => {
        if (sync.next_sync_at) {
            return formatUTC(sync.next_sync_at);
        }
        if (sync.deadline_at <= Date.now()) {
            return 'None (expired)';
        }
        if (sync.sync_mode === 'continuous') {
            return 'Pending in continuous queue';
        }
        return sync.last_synced_at ? 'None before deadline' : 'Pending first sync';
    };

    stopSync = async () => {
        const sync = this.state.selected;
        if (!sync || this.state.busy) {
            return;
        }
        this.setState({selected: null, busy: true, error: '', message: ''});
        try {
            const result = await this.client.doFetch(`${this.url}/stop`, {
                method: 'post',
                body: JSON.stringify({team_id: sync.team_id, channel_id: sync.channel_id || '', group_email: sync.group_email, record_hash: sync.record_hash}),
            });
            await this.refresh();
            if (!this.unmounted) {
                this.setState({message: result.message});
            }
        } catch (error) {
            if (!this.unmounted) {
                this.setState({busy: false, error: error.message || 'Could not stop the sync. Please retry.'});
            }
        }
    };

    cancelRemoval = async () => {
        const removal = this.state.selectedRemoval;
        if (!removal || this.state.busy) {
            return;
        }
        this.setState({selectedRemoval: null, busy: true, error: '', message: ''});
        try {
            const result = await this.client.doFetch(`${this.removalsUrl}/cancel`, {
                method: 'post',
                body: JSON.stringify({id: removal.id}),
            });
            await this.refresh();
            if (!this.unmounted) {
                this.setState({message: result.message});
            }
        } catch (error) {
            if (!this.unmounted) {
                this.setState({busy: false, error: error.message || 'Could not cancel the scheduled removal. Please retry.'});
            }
        }
    };

    renderRemoval = (removal) => (
        <li
            key={removal.id}
            style={styles.sync}
        >
            <strong>{`${removal.team_name}: remove ${removal.selection}`}</strong>
            <div>{`Removal: ${removal.scheduled_at ? formatUTC(removal.scheduled_at) : 'Paused (invalid removal time setting)'} · State: ${removal.state}`}</div>
            <div>{`Exemptions: ${removal.exemptions}`}</div>
            <div>{`Direct messages: ${removal.dm ? `yes${removal.contact ? `, contact ${removal.contact}` : ''}` : 'no'}`}</div>
            <div>{`Creator: @${removal.creator_name} · ID: ${removal.id}`}</div>
            <button
                type='button'
                className='btn btn-link'
                disabled={this.state.busy}
                aria-label={`Cancel scheduled removal ${removal.id} from team ${removal.team_name}`}
                onClick={() => this.setState({selectedRemoval: removal})}
            >
                {'Cancel removal'}
            </button>
        </li>
    );

    renderSync = (sync) => (
        <li
            key={sync.group_email}
            style={styles.sync}
        >
            <strong>{sync.group_name || sync.group_email}</strong>
            {sync.group_name && <span>{` (${sync.group_email})`}</span>}
            {/* <div>{sync.channel_id ? 'Channel sync' : 'Team sync'}</div> */}
            <div>{`Creator: ${sync.creator_name ? `@${sync.creator_name}` : `Unknown user (${sync.created_by || 'no ID'})`}`}</div>
            <div>{`Scheduled Google account: ${sync.acting_email || 'Unknown'}`}</div>
            <div>{`Deadline: ${formatUTC(sync.deadline_at)}${sync.deadline_at <= Date.now() ? ' · Expired, awaiting cleanup' : ''}`}</div>
            <button
                type='button'
                className='btn btn-link'
                disabled={this.state.busy}
                aria-label={`Stop syncing ${sync.group_email} to ${sync.channel_id ? `channel ${sync.channel_display_name || sync.channel_name || sync.channel_id}` : `team ${sync.team_name || sync.team_id}`}`}
                onClick={() => this.setState({selected: sync})}
            >
                {'Stop sync'}
            </button>
            {/* <div>{sync.last_synced_at ? `Last synced: ${formatUTC(sync.last_synced_at)}` : 'First sync pending'}</div> */}
            {/* <div>{`Next sync: ${this.nextSyncLabel(sync)}`}</div> */}
        </li>
    );

    renderChannel = (channel) => (
        <div
            key={channel.id}
            style={styles.channel}
        >
            <strong>{channel.name}</strong>
            <small style={styles.meta}>{`${channel.channelName ? ` ~${channel.channelName}` : ''}${channel.deleted ? ' · Archived' : ''}`}</small>
            <ul style={styles.list}>{channel.syncs.sort((a, b) => a.group_email.localeCompare(b.group_email)).map(this.renderSync)}</ul>
        </div>
    );

    renderTeam = (team) => (
        <details
            key={team.id}
            style={styles.team}
            aria-label={`Team: ${team.name}`}
        >
            <summary
                style={styles.teamHeading}
                className='fkth-google-sync-team-heading'
            >
                {team.name}
            </summary>
            {team.syncs.length > 0 && (
                <div style={styles.teamSyncs}>
                    <strong>{'Team syncs'}</strong>
                    <ul style={styles.list}>{team.syncs.sort((a, b) => a.group_email.localeCompare(b.group_email)).map(this.renderSync)}</ul>
                </div>
            )}
            {Array.from(team.channels.values()).sort((a, b) => a.name.localeCompare(b.name)).map(this.renderChannel)}
        </details>
    );

    render() {
        const teams = new Map();
        for (const sync of this.state.syncs) {
            if (!teams.has(sync.team_id)) {
                teams.set(sync.team_id, {id: sync.team_id, name: sync.team_name || `Unknown team (${sync.team_id || 'no ID'})`, syncs: [], channels: new Map()});
            }
            const team = teams.get(sync.team_id);
            if (!sync.channel_id) {
                team.syncs.push(sync);
                continue;
            }
            if (!team.channels.has(sync.channel_id)) {
                team.channels.set(sync.channel_id, {
                    id: sync.channel_id,
                    name: sync.channel_display_name || sync.channel_name || `Unknown channel (${sync.channel_id || 'no ID'})`,
                    channelName: sync.channel_name,
                    deleted: sync.channel_deleted,
                    syncs: [],
                });
            }
            team.channels.get(sync.channel_id).syncs.push(sync);
        }

        return (
            <div aria-busy={this.state.busy}>
                <style>
                    {'.fkth-google-sync-team-heading::marker {content: "";} .fkth-google-sync-team-heading::-webkit-details-marker {display: none;}'}
                </style>
                <div style={styles.heading}>
                    <strong>{'Google Group Syncs'}</strong>
                    <button
                        type='button'
                        className='btn btn-link'
                        style={styles.button}
                        disabled={this.state.busy}
                        onClick={this.refresh}
                    >
                        {'Refresh'}
                    </button>
                </div>
                <p className='help-text'>
                    {'Configured syncs across teams. Team syncs are listed before channel syncs. Expired syncs are shown until they are cleaned up.'}
                </p>
                {this.state.message && <p role='status'>{this.state.message}</p>}
                {!this.state.busy && !this.state.error && <p>{this.state.cycle}</p>}
                {this.state.busy && <p role='status'>{'Loading Google Group syncs…'}</p>}
                {this.state.error && (
                    <p
                        role='alert'
                        style={{...styles.notice, ...styles.error}}
                    >
                        {this.state.error}
                    </p>
                )}
                {!this.state.busy && !this.state.error && teams.size === 0 && <p>{'No Google Group syncs configured.'}</p>}
                {Array.from(teams.values()).sort((a, b) => a.name.localeCompare(b.name)).map(this.renderTeam)}
                {this.state.removals.length > 0 && (
                    <div>
                        <strong>{'Scheduled team removals'}</strong>
                        <ul style={styles.list}>{this.state.removals.map(this.renderRemoval)}</ul>
                    </div>
                )}
                <ConfirmModal
                    show={Boolean(this.state.selected)}
                    title='Stop Google Group sync'
                    message={this.state.selected ? `Stop syncing ${this.state.selected.group_email} to ${this.state.selected.channel_id ? `channel ${this.state.selected.channel_display_name || this.state.selected.channel_name || this.state.selected.channel_id}` : `team ${this.state.selected.team_name || this.state.selected.team_id}`}? Existing members will remain.` : ''}
                    confirmButtonText='Stop sync'
                    confirmButtonClass='btn btn-danger'
                    onConfirm={this.stopSync}
                    onCancel={() => this.setState({selected: null})}
                />
                <ConfirmModal
                    show={Boolean(this.state.selectedRemoval)}
                    title='Cancel scheduled removal'
                    message={this.state.selectedRemoval ? `Cancel scheduled removal ${this.state.selectedRemoval.id} from team ${this.state.selectedRemoval.team_name}? Users already removed stay removed.` : ''}
                    confirmButtonText='Cancel removal'
                    confirmButtonClass='btn btn-danger'
                    onConfirm={this.cancelRemoval}
                    onCancel={() => this.setState({selectedRemoval: null})}
                />
            </div>
        );
    }
}

const styles = {
    heading: {display: 'flex', alignItems: 'center', justifyContent: 'space-between'},
    team: {border: '1px solid #ddd', borderRadius: 4, margin: '16px 0', overflowWrap: 'anywhere'},
    teamHeading: {display: 'block', margin: 0, padding: '12px 16px 12px 28px', background: 'rgba(0, 0, 0, .03)', fontWeight: 600, cursor: 'pointer'},
    teamSyncs: {margin: '16px 16px 12px', paddingLeft: 12, borderLeft: '2px solid #ddd'},
    channel: {margin: '16px 16px 12px', paddingLeft: 12, borderLeft: '2px solid #ddd'},
    list: {listStyle: 'none', padding: 0, margin: '4px 0 0'},
    sync: {marginBottom: 8, padding: '8px 0 8px 12px', borderLeft: '2px solid #ddd'},
    meta: {opacity: 0.7},
    button: {minHeight: 44, flexShrink: 0},
    notice: {margin: '20px 0', padding: '14px 16px', border: '1px solid rgba(22, 109, 224, .3)', borderRadius: 4, background: 'rgba(22, 109, 224, .06)'},
    error: {borderColor: 'rgba(194, 48, 48, .4)', background: 'rgba(194, 48, 48, .06)'},
};
