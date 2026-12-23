import React, {act} from 'react';

import {render, unmount} from 'test_utils/react_dom';

import createSelectSetting from './select_setting_factory';

jest.mock('react-redux', () => ({
    connect: () => (Component) => Component,
}));

jest.mock('./inputs/users_input', () => {
    // eslint-disable-next-line global-require
    const mockReact = require('react');
    return ({isMulti, isClearable, onChange, users}) => mockReact.createElement(
        mockReact.Fragment,
        null,
        mockReact.createElement(
            'button',
            {
                'data-selected': JSON.stringify(users),
                onClick: () => onChange(isMulti ? [{id: 'next-user'}, {id: 'other-user'}] : {id: 'next-user'}),
                type: 'button',
            },
            'Select users',
        ),
        isClearable && mockReact.createElement('button', {onClick: () => onChange(null), type: 'button'}, 'Clear user'),
    );
});

jest.mock('./inputs/channels_input', () => {
    // eslint-disable-next-line global-require
    const mockReact = require('react');
    return ({channels, onChange}) => mockReact.createElement(
        mockReact.Fragment,
        null,
        mockReact.createElement(
            'button',
            {
                'data-selected': JSON.stringify(channels),
                onClick: () => onChange([{id: 'next-channel'}]),
                type: 'button',
            },
            'Select channels',
        ),
        mockReact.createElement('button', {onClick: () => onChange(null), type: 'button'}, 'Clear channel'),
    );
});

jest.mock('./inputs/groups_input', () => {
    // eslint-disable-next-line global-require
    const mockReact = require('react');
    return ({groups, onChange}) => mockReact.createElement(
        'button',
        {
            'data-selected': JSON.stringify(groups),
            onClick: () => onChange([...groups, {id: 'next-group'}]),
            type: 'button',
        },
        'Select groups',
    );
});

let container;

const renderSetting = async (Setting, props) => {
    await act(async () => {
        render(<Setting {...props}/>, container);
        await Promise.resolve();
        await Promise.resolve();
    });
};

beforeEach(() => {
    container = document.createElement('div');
    document.body.appendChild(container);
});

afterEach(() => {
    unmount(container);
    container.remove();
});

it.each([
    {
        isMulti: false,
        value: 'saved-user',
        expected: 'next-user',
    },
    {
        isMulti: true,
        value: ['saved-user'],
        expected: ['next-user', 'other-user'],
    },
])('hydrates and serializes user selections (multi: $isMulti)', async ({isMulti, value, expected}) => {
    const Setting = createSelectSetting({type: 'users', placeholder: 'Select users', isMulti});
    const onChange = jest.fn();
    const setSaveNeeded = jest.fn();
    const actions = {
        getChannel: jest.fn(),
        getTeam: jest.fn(),
        getUser: jest.fn((id) => Promise.resolve({data: {id, username: id}})),
    };

    await renderSetting(Setting, {actions, id: 'users', onChange, setSaveNeeded, value});

    expect(container.querySelector('button').getAttribute('data-selected')).toBe(JSON.stringify([{id: 'saved-user', username: 'saved-user'}]));
    expect(actions.getUser).toHaveBeenCalledWith('saved-user');
    act(() => container.querySelector('button').click());
    expect(onChange).toHaveBeenCalledWith('users', expected);
    expect(setSaveNeeded).toHaveBeenCalledTimes(1);
});

it('hydrates channel labels and serializes selected channel IDs', async () => {
    const Setting = createSelectSetting({type: 'channels', placeholder: 'Select channels', isMulti: true});
    const onChange = jest.fn();
    const setSaveNeeded = jest.fn();
    const actions = {
        getChannel: jest.fn((id) => Promise.resolve({data: {id, team_id: 'team-id'}})),
        getTeam: jest.fn(() => Promise.resolve({data: {display_name: 'Team'}})),
        getUser: jest.fn(),
    };

    await renderSetting(Setting, {actions, id: 'channels', onChange, setSaveNeeded, value: ['saved-channel']});

    expect(container.querySelector('button').getAttribute('data-selected')).toBe(JSON.stringify([{
        id: 'saved-channel',
        team_id: 'team-id',
        team_display_name: 'Team',
    }]));
    act(() => container.querySelector('button').click());
    expect(onChange).toHaveBeenCalledWith('channels', ['next-channel']);
    expect(setSaveNeeded).toHaveBeenCalledTimes(1);
});

it('clears a single channel setting and marks it for saving', async () => {
    const Setting = createSelectSetting({type: 'channels', placeholder: 'Select channel'});
    const onChange = jest.fn();
    const setSaveNeeded = jest.fn();
    const actions = {
        getChannel: jest.fn((id) => Promise.resolve({data: {id, team_id: 'team-id'}})),
        getTeam: jest.fn(() => Promise.resolve({data: {display_name: 'Team'}})),
        getUser: jest.fn(),
    };

    await renderSetting(Setting, {actions, id: 'moderation', onChange, setSaveNeeded, value: 'saved-channel'});
    act(() => container.querySelectorAll('button')[1].click());
    expect(onChange).toHaveBeenCalledWith('moderation', null);
    expect(setSaveNeeded).toHaveBeenCalledTimes(1);
    expect(container.querySelector('button').getAttribute('data-selected')).toBe('[]');
});

it('preserves unavailable group IDs alongside hydrated groups when editing', async () => {
    const Setting = createSelectSetting({type: 'groups', placeholder: 'Groups', isMulti: true});
    const onChange = jest.fn();
    const setSaveNeeded = jest.fn();
    const log = jest.spyOn(console, 'error').mockImplementation(jest.fn());
    const actions = {
        getUser: jest.fn(),
        getTeam: jest.fn(),
        getChannel: jest.fn(),
        getGroup: jest.fn((id) => Promise.resolve(id === 'missing' ? {error: new Error('Unavailable')} : {data: {id, display_name: 'Group'}})),
    };
    try {
        await renderSetting(Setting, {actions, id: 'groups', value: ['saved', 'missing'], onChange, setSaveNeeded});
        expect(container.querySelector('button').getAttribute('data-selected')).toBe(JSON.stringify([{id: 'saved', display_name: 'Group'}, 'missing']));
        expect(log).toHaveBeenCalled();
        act(() => container.querySelector('button').click());
        expect(onChange).toHaveBeenCalledWith('groups', ['saved', 'missing', 'next-group']);
        expect(setSaveNeeded).toHaveBeenCalledTimes(1);
    } finally {
        log.mockRestore();
    }
});

it('allows clearing a configured bot account when the user selector is clearable', async () => {
    const Setting = createSelectSetting({type: 'users', placeholder: 'Bot', isClearable: true});
    const onChange = jest.fn();
    const actions = {
        getUser: jest.fn((id) => Promise.resolve({data: {id}})),
        getTeam: jest.fn(),
        getChannel: jest.fn(),
    };
    await renderSetting(Setting, {actions, id: 'bot', value: 'saved', onChange, setSaveNeeded: jest.fn()});
    act(() => container.querySelectorAll('button')[1].click());
    expect(onChange).toHaveBeenCalledWith('bot', null);
});
