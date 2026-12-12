import React from 'react';
import PropTypes from 'prop-types';
import Client4 from 'mattermost-redux/client/client4';

import ChannelHierarchy from '../../../../webapp/src/shared/components/admin_settings/channel_hierarchy';
import manifest from '../../plugin.json';

class SelectorBotChannels extends React.PureComponent {
    static propTypes = {
        config: PropTypes.object.isRequired,
        pluginId: PropTypes.string,
        muted: PropTypes.bool,
    };

    constructor(props) {
        super(props);
        this.client = new Client4();
        this.client.setUrl((props.config.ServiceSettings?.SiteURL || '').replace(/\/$/, ''));
        this.url = `${this.client.getUrl()}/plugins/${props.pluginId || manifest.id}/${props.muted ? 'muted-channels' : 'notification-free-channels'}`;
        this.state = {channels: [], enabled: false, busy: true, error: ''};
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
            if (!this.unmounted) {
                this.setState({channels: result.channels, enabled: result.enabled});
            }
        } catch (error) {
            if (!this.unmounted) {
                this.setState({channels: [], error: error.message || `Could not load ${this.props.muted ? 'muted' : 'notification-free'} channels. Refresh to try again.`});
            }
        } finally {
            if (!this.unmounted) {
                this.setState({busy: false});
            }
        }
    };

    renderChannel = (channel) => (
        <li
            key={channel.id}
            style={styles.channel}
        >
            {channel.display_name}
            <small style={styles.meta}>{` ~${channel.name}${channel.type === 'P' ? ' · Private' : ''}`}</small>
        </li>
    );

    render() {
        const {channels, enabled, busy, error} = this.state;
        const label = this.props.muted ? 'Muted' : 'Notification-free';
        return (
            <div aria-busy={busy}>
                <div style={styles.heading}>
                    <strong>{`${label} channels`}</strong>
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
                <p className='help-text'>
                    {'Channels where the bot is a channel admin, using the saved town-square setting. Change the bot’s channel membership or role to change this list.'}
                </p>
                {!busy && !error && !enabled && (
                    <p
                        role='status'
                        style={styles.notice}
                    >
                        {`${label} handling is disabled. These channels are eligible when it is enabled.`}
                    </p>
                )}
                {error && (
                    <p
                        role='alert'
                        style={{...styles.notice, ...styles.error}}
                    >
                        {error}
                    </p>
                )}
                {!busy && !error && channels.length === 0 && <p>{`No eligible ${label.toLowerCase()} channels.`}</p>}
                <ChannelHierarchy
                    channels={channels}
                    renderChannel={this.renderChannel}
                />
            </div>
        );
    }
}

export function NotificationFreeChannels(props) {
    return (
        <SelectorBotChannels
            {...props}
            muted={false}
        />
    );
}

export function MutedChannels(props) {
    return (
        <SelectorBotChannels
            {...props}
            muted={true}
        />
    );
}

const styles = {
    heading: {display: 'flex', alignItems: 'center', justifyContent: 'space-between'},
    button: {minHeight: 44, flexShrink: 0},
    notice: {margin: '20px 0', padding: '14px 16px', border: '1px solid rgba(22, 109, 224, .3)', borderRadius: 4, background: 'rgba(22, 109, 224, .06)'},
    error: {borderColor: 'rgba(194, 48, 48, .4)', background: 'rgba(194, 48, 48, .06)'},
    channel: {padding: '4px 0'},
    meta: {opacity: 0.7},
};
