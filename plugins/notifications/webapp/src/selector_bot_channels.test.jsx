import React, {act} from 'react';
import {render, unmount} from 'test_utils/react_dom';

import {Client4} from 'mattermost-redux/client';

import {NotificationFreeChannels, MutedChannels} from './selector_bot_channels';

jest.mock('mattermost-redux/client', () => ({
    Client4: {
        setUrl: jest.fn(),
        getUrl: jest.fn(),
        doFetch: jest.fn(),
        getTeams: jest.fn(),
    },
}));

let container;
let client;
let onChange;
let registerSaveAction;

const channel = (id, team, category = '') => ({
    id,
    name: id,
    display_name: id.toUpperCase(),
    team_id: team,
    team_display_name: team,
    default_category_name: category,
    type: 'O',
});

async function mount() {
    await act(async () => {
        render(
            <NotificationFreeChannels
                config={{}}
                onChange={onChange}
                registerSaveAction={registerSaveAction}
            />,
            container,
        );
    });
}

beforeEach(() => {
    container = document.createElement('div');
    document.body.appendChild(container);
    onChange = jest.fn();
    registerSaveAction = jest.fn();
    client = Client4;
    client.setUrl.mockReset();
    client.getUrl.mockReturnValue('');
    client.doFetch.mockResolvedValue({
        enabled: true,
        channels: [channel('z', 'Zulu'), channel('b', 'Alpha', 'Info'), channel('a', 'Alpha', 'Info'), {...channel('private', 'Alpha'), type: 'P'}],
    });
});

afterEach(() => {
    unmount(container);
    container.remove();
});

it('groups current channels by team and category without mutation controls', async () => {
    await mount();
    const teams = container.querySelectorAll('details');
    expect(Array.from(teams, (team) => team.querySelector('summary').textContent)).toEqual(['Alpha', 'Zulu']);
    expect(Array.from(teams, (team) => team.open)).toEqual([false, false]);
    const categories = teams[0].querySelectorAll('strong');
    expect(Array.from(categories, (category) => category.textContent)).toEqual(['Channels', 'Info']);
    expect(Array.from(categories[1].parentElement.querySelectorAll('li'), (item) => item.textContent)).toEqual(['A ~a', 'B ~b']);
    expect(teams[0].textContent).toContain('PRIVATE ~private · Private');
    expect(container.querySelectorAll('button')).toHaveLength(1);
    expect(container.querySelector('input')).toBeNull();
    expect(onChange).not.toHaveBeenCalled();
    expect(registerSaveAction).not.toHaveBeenCalled();
    expect(client.doFetch).toHaveBeenCalledWith(expect.stringContaining('/notification-free-channels'), {method: 'get'});
});

it('refreshes current channels and indicates disabled handling', async () => {
    await mount();
    client.doFetch.mockResolvedValue({enabled: false, channels: [channel('new', 'Other')]});
    await act(async () => {
        container.querySelector('button').click();
    });
    expect(container.textContent).toContain('disabled');
    expect(container.textContent).toContain('NEW');
    expect(container.textContent).not.toContain('PRIVATE');
    expect(onChange).not.toHaveBeenCalled();
});

it('reports failures without showing stale channels and supports empty results', async () => {
    await mount();
    client.doFetch.mockRejectedValue(new Error('Unavailable'));
    await act(async () => {
        container.querySelector('button').click();
    });

    expect(container.querySelector('[role="alert"]').textContent).toContain('Unavailable');
    expect(container.textContent).not.toContain('PRIVATE');
    client.doFetch.mockResolvedValue({enabled: true, channels: []});
    await act(async () => {
        container.querySelector('button').click();
    });
    expect(container.textContent).toContain('No eligible notification-free channels');
    expect(container.querySelector('[role="alert"]')).toBeNull();
});

it('shows muted channels through the same read-only control', async () => {
    await act(async () => {
        render(<MutedChannels config={{}}/>, container);
    });
    expect(container.textContent).toContain('Muted channels');
    expect(container.textContent).toContain('PRIVATE');
    expect(container.querySelector('input')).toBeNull();
    expect(client.doFetch).toHaveBeenCalledWith(expect.stringContaining('/muted-channels'), {method: 'get'});
});
