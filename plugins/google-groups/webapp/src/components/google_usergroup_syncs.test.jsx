import React, {act} from 'react';
import {render, unmount} from 'test_utils/react_dom';

import {Client4} from 'mattermost-redux/client';

import GoogleUsergroupSyncs, {validate} from './google_usergroup_syncs';

jest.mock('mattermost-redux/client', () => ({
    Client4: {
        setUrl: jest.fn(),
        getUrl: jest.fn(),
        doFetch: jest.fn(),
        getTeams: jest.fn(),
    },
}));

jest.mock('react-redux', () => ({
    connect: () => (Component) => (props) => {
        // eslint-disable-next-line global-require
        const mockReact = require('react');
        return mockReact.createElement(Component, {
            ...props,
            actions: {getProfilesByIds: () => Promise.resolve({data: []})},
        });
    },
}));

jest.mock('../../../../../webapp/src/shared/components/admin_settings/inputs/users_input', () => {
    // eslint-disable-next-line global-require
    const mockReact = require('react');
    return ({onChange}) => mockReact.createElement('button', {
        type: 'button',
        onClick: () => onChange([{id: 'excluded-user'}, {id: 'second-user'}]),
    }, 'Select excluded users');
});

test('validates usergroup mappings and rejects duplicates and other domains', () => {
    const entry = {usergroup: '@example', group_email: 'group@fysiksektionen.se', excluded_users: ['user-id']};
    expect(validate([entry])).toBe('');
    expect(validate([entry, entry])).toMatch(/duplicates/);
    expect(validate([{...entry, usergroup: 'example'}])).toMatch(/@usergroup/);
    expect(validate([{...entry, group_email: 'group@example.org'}])).toMatch(/fysiksektionen/);
    expect(validate([{...entry, group_email: 'group'}])).toMatch(/fysiksektionen/);
});

test('emits a mapping with multi-selected user IDs', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const onChange = jest.fn();
    const setSaveNeeded = jest.fn();
    await act(async () => {
        render(
            <GoogleUsergroupSyncs
                id='GoogleGroupsUsergroupSyncs'
                config={{ServiceSettings: {}}}
                value={[{usergroup: '@example', group_email: 'group@fysiksektionen.se', excluded_users: []}]}
                onChange={onChange}
                setSaveNeeded={setSaveNeeded}
            />,
            container,
        );
        await Promise.resolve();
    });

    act(() => container.querySelector('button').click());
    expect(onChange).toHaveBeenLastCalledWith('GoogleGroupsUsergroupSyncs', [{
        usergroup: '@example',
        group_email: 'group@fysiksektionen.se',
        excluded_users: ['excluded-user', 'second-user'],
    }]);
    expect(setSaveNeeded).toHaveBeenCalled();
    unmount(container);
    container.remove();
});

test('shows validation errors and marks only valid changes for saving', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const onChange = jest.fn();
    const setSaveNeeded = jest.fn();
    const renderMapping = (usergroup) => {
        render(
            <GoogleUsergroupSyncs
                id='sync'
                config={{ServiceSettings: {}}}
                value={[{usergroup, group_email: 'group@fysiksektionen.se', excluded_users: []}]}
                onChange={onChange}
                setSaveNeeded={setSaveNeeded}
            />,
            container,
        );
    };

    await act(async () => renderMapping('invalid'));
    expect(container.querySelector('[role="alert"]').textContent).toMatch(/@usergroup/);
    act(() => container.querySelector('button').click());
    expect(onChange).toHaveBeenCalled();
    expect(setSaveNeeded).not.toHaveBeenCalled();

    // Remount because the matrix intentionally keeps its own draft state.
    unmount(container);
    await act(async () => renderMapping('@valid'));
    expect(container.querySelector('[role="alert"]')).toBeNull();
    act(() => container.querySelector('button').click());
    expect(setSaveNeeded).toHaveBeenCalledTimes(1);
    unmount(container);
    container.remove();
});

test('runs the saved usergroup configuration and reports failures', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const client = Client4;
    client.setUrl.mockReset();
    client.getUrl.mockReturnValue('https://example.org');
    client.doFetch.mockReset();
    client.doFetch.mockResolvedValueOnce({message: 'Usergroup syncs completed using the saved configuration.'}).mockRejectedValueOnce(new Error('Sync failed'));
    await act(async () => {
        render(
            <GoogleUsergroupSyncs
                id='sync'
                config={{ServiceSettings: {SiteURL: 'https://example.org/'}}}
                value={[]}
                onChange={jest.fn()}
                setSaveNeeded={jest.fn()}
            />, container,
        );
    });
    const button = Array.from(container.querySelectorAll('button')).find((item) => item.textContent === 'Sync now');
    await act(async () => button.click());
    expect(client.doFetch).toHaveBeenCalledWith('https://example.org/plugins/se.fysiksektionen.mattermost.google-groups/google-groups/usergroup-syncs/run', {method: 'post'});
    expect(container.textContent).toContain('Usergroup syncs completed using the saved configuration.');
    await act(async () => button.click());
    expect(container.querySelector('[role="alert"]').textContent).toBe('Sync failed');
    unmount(container);
    container.remove();
});
