import {ChannelTypes} from 'mattermost-redux/action_types';
import {batchActions} from 'mattermost-redux/types/actions';
import Client4 from 'mattermost-redux/client/client4';

import manifest from '../../plugins/team-channels/plugin.json';

// Server-initiated team leaves bypass the webapp's per-channel leave cleanup.
export function registerTeamLeaveCleanup(registry, store) {
    registry.registerWebSocketEventHandler('leave_team', async (event) => {
        const {user_id: userID, team_id: teamID} = event.data;
        const state = store.getState();
        if (!userID || userID !== state.entities.users.currentUserId || !teamID) {
            return;
        }

        try {
            const client = new Client4();
            client.setUrl((state.entities.general?.config?.SiteURL || '').replace(/\/$/, ''));
            const status = await client.doFetch(`${client.getUrl()}/plugins/${manifest.id}/status`, {method: 'get'});
            if (!status.team_leave_cleanup) {
                return;
            }
        } catch (error) {
            // eslint-disable-next-line no-console
            console.error('Could not check team leave cleanup status.', error);
            return;
        }

        const {channels, channelsInTeam, myMembers} = state.entities.channels;
        const actions = [];
        const leftChannels = new Set();
        for (const member of Object.values(myMembers)) {
            const channel = channels[member.channel_id];
            if (channel && channel.team_id === teamID) {
                actions.push({type: ChannelTypes.LEAVE_CHANNEL, data: channel});
                leftChannels.add(channel.id);
            }
        }

        // The native team-leave handler clears posts for all known channels,
        // including channels that are no longer in myMembers.
        for (const channelId of channelsInTeam[teamID] || []) {
            if (!leftChannels.has(channelId)) {
                actions.push({type: 'RESET_POSTS_IN_CHANNEL', channelId});
            }
        }
        if (state.entities.teams.currentTeamId === teamID) {
            actions.push({type: ChannelTypes.SELECT_CHANNEL, data: ''});
        }
        if (actions.length) {
            store.dispatch(batchActions(actions));
        }
    });
}
