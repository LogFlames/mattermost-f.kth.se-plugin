import React, {act} from 'react';
import {render, unmount} from 'test_utils/react_dom';

import {Client4} from 'mattermost-redux/client';

import manifest from '../../../plugin.json';

import GoogleGroupsTeamRemovalStatus from './google_groups_team_removal_status';

jest.mock('mattermost-redux/client', () => ({
    Client4: {
        setUrl: jest.fn(),
        getUrl: jest.fn(),
        doFetch: jest.fn(),
    },
}));

const removalsURL = `https://example.org/plugins/${manifest.id}/google-groups/removals`;
let container;

async function mount() {
    await act(async () => {
        render(<GoogleGroupsTeamRemovalStatus config={{ServiceSettings: {SiteURL: 'https://example.org/'}}}/>, container);
    });
}

beforeEach(() => {
    container = document.createElement('div');
    document.body.appendChild(container);
    Client4.getUrl.mockReturnValue('https://example.org');
    Client4.doFetch.mockReset();
});

afterEach(() => {
    unmount(container);
    container.remove();
});

it('shows scheduled removal status and confirms before cancelling and refreshing', async () => {
    const removal = {id: 'job1', team_name: 'Year 27', selection: 'all team members', exemptions: 'none', scheduled_at: Date.UTC(2027, 9, 1, 12), state: 'pending', dm: true, contact: '@helpdesk', creator_name: 'admin'};
    Client4.doFetch.mockResolvedValueOnce({removals: [removal]}).
        mockResolvedValueOnce({message: 'Scheduled removal cancelled.'}).
        mockResolvedValueOnce({removals: []});
    await mount();

    expect(Client4.doFetch).toHaveBeenNthCalledWith(1, removalsURL, {method: 'get'});
    expect(container.textContent).toContain('Year 27: remove all team members');
    expect(container.textContent).toContain('2027-10-01 12:00:00 UTC');
    expect(container.textContent).toContain('pending');
    expect(container.textContent).toContain('Exemptions: none');
    expect(container.textContent).toContain('contact @helpdesk');
    expect(container.textContent).toContain('@admin');
    const cancelRemoval = container.querySelector('[aria-label="Cancel scheduled removal job1 from team Year 27"]');
    await act(async () => cancelRemoval.click());
    expect(document.body.textContent).toContain('Users already removed stay removed.');
    await act(async () => document.getElementById('cancelModalButton').click());
    expect(Client4.doFetch).toHaveBeenCalledTimes(1);
    await act(async () => cancelRemoval.click());
    await act(async () => document.getElementById('confirmModalButton').click());

    expect(Client4.doFetch).toHaveBeenNthCalledWith(2, `${removalsURL}/cancel`, {
        method: 'post',
        body: JSON.stringify({id: 'job1'}),
    });
    expect(Client4.doFetch).toHaveBeenNthCalledWith(3, removalsURL, {method: 'get'});
    expect(container.textContent).toContain('Scheduled removal cancelled.');
    expect(container.textContent).toContain('No scheduled team removals.');
    expect(container.textContent).not.toContain('Year 27');
});

it('reports an invalid response and can refresh to show paused removals', async () => {
    Client4.doFetch.mockResolvedValueOnce({syncs: [], cycle: 'Hourly'}).
        mockResolvedValueOnce({removals: [{id: 'job1', team_name: 'Year 27', scheduled_at: 0}]});
    await mount();

    expect(container.querySelector('[role="alert"]').textContent).toContain('Invalid scheduled team removal response');
    expect(container.textContent).not.toContain('No scheduled team removals.');
    await act(async () => container.querySelector('button').click());
    expect(container.querySelector('[role="alert"]')).toBeNull();
    expect(container.textContent).toContain('Paused (invalid removal time setting)');
});
