import React from 'react';
import PropTypes from 'prop-types';
import {Client4} from 'mattermost-redux/client';

import manifest from '../../../plugin.json';
import ConfirmModal from '../../../../../webapp/src/shared/components/widgets/confirmation_modal';

import formatUTC from '../format_utc';

export default class GoogleGroupsTeamRemovalStatus extends React.PureComponent {
    static propTypes = {
        config: PropTypes.object.isRequired,
    };

    constructor(props) {
        super(props);
        Client4.setUrl((props.config.ServiceSettings?.SiteURL || '').replace(/\/$/, ''));
        this.url = `${Client4.getUrl()}/plugins/${manifest.id}/google-groups/removals`;
        this.state = {removals: [], busy: true, error: '', message: '', selectedRemoval: null};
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
            const result = await Client4.doFetch(this.url, {method: 'get'});
            if (!Array.isArray(result?.removals)) {
                throw new Error('Invalid scheduled team removal response. Please retry.');
            }
            if (!this.unmounted) {
                this.setState({removals: result.removals});
            }
        } catch (error) {
            if (!this.unmounted) {
                this.setState({error: error.message || 'Could not load scheduled team removals. Please retry.'});
            }
        } finally {
            if (!this.unmounted) {
                this.setState({busy: false});
            }
        }
    };

    cancelRemoval = async () => {
        const {selectedRemoval, busy} = this.state;
        if (!selectedRemoval || busy) {
            return;
        }
        this.setState({selectedRemoval: null, busy: true, error: '', message: ''});
        try {
            const result = await Client4.doFetch(`${this.url}/cancel`, {
                method: 'post',
                body: JSON.stringify({id: selectedRemoval.id}),
            });
            if (!this.unmounted) {
                this.setState({message: result.message});
                await this.refresh();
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
            style={styles.removal}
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

    render() {
        const {removals, busy, error, message, selectedRemoval} = this.state;
        return (
            <div aria-busy={busy}>
                <div style={styles.heading}>
                    <strong>{'Scheduled team removal status'}</strong>
                    <button
                        type='button'
                        className='btn btn-link'
                        style={styles.button}
                        disabled={busy}
                        onClick={this.refresh}
                    >
                        {'Refresh'}
                    </button>
                </div>
                {message && <p role='status'>{message}</p>}
                {busy && <p role='status'>{'Loading scheduled team removals…'}</p>}
                {error && <p role='alert'>{error}</p>}
                {!busy && !error && removals.length === 0 && <p>{'No scheduled team removals.'}</p>}
                {removals.length > 0 && <ul style={styles.list}>{removals.map(this.renderRemoval)}</ul>}
                <ConfirmModal
                    show={Boolean(selectedRemoval)}
                    title='Cancel scheduled removal'
                    message={selectedRemoval ? `Cancel scheduled removal ${selectedRemoval.id} from team ${selectedRemoval.team_name}? Users already removed stay removed.` : ''}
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
    list: {listStyle: 'none', padding: 0, margin: '4px 0 0'},
    removal: {marginBottom: 8, padding: '8px 0 8px 12px', borderLeft: '2px solid #ddd', overflowWrap: 'anywhere'},
    button: {minHeight: 44, flexShrink: 0},
};
