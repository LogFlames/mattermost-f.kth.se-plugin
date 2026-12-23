import React, {act} from 'react';

import {render, unmount} from 'test_utils/react_dom';

import ChannelsInput from './channels_input';

jest.mock('react-select/async', () => {
    // eslint-disable-next-line global-require
    const mockReact = require('react');
    return ({isClearable, onChange}) => mockReact.createElement('button', {
        disabled: !isClearable,
        onClick: () => onChange(null),
        type: 'button',
    }, 'Clear');
});

it.each([
    {isMulti: false, clearable: true},
    {isMulti: true, clearable: false},
    {clearable: false},
])('allows clearing only an explicit single channel selection (multi: $isMulti)', ({isMulti, clearable}) => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const onChange = jest.fn();
    const actions = {searchChannels: jest.fn(), getTeams: jest.fn()};

    act(() => {
        render(
            <ChannelsInput
                actions={actions}
                channels={[{id: 'channel'}]}
                isMulti={isMulti}
                onChange={onChange}
            />,
            container,
        );
    });

    const clear = container.querySelector('button');
    expect(clear.disabled).toBe(!clearable);
    act(() => clear.click());
    expect(onChange).toHaveBeenCalledTimes(clearable ? 1 : 0);
    if (clearable) {
        expect(onChange).toHaveBeenCalledWith(null);
    }

    unmount(container);
    container.remove();
});

it('offers only public channels when publicOnly is set', async () => {
    jest.useFakeTimers();
    const container = document.createElement('div');
    document.body.appendChild(container);
    const actions = {
        searchChannels: jest.fn().mockResolvedValue({data: [
            {id: 'public', type: 'O', team_id: 'team'},
            {id: 'private', type: 'P', team_id: 'team'},
            {id: 'dm', type: 'D', team_id: 'team'},
        ]}),
        getTeams: jest.fn().mockResolvedValue({data: [{id: 'team', display_name: 'Team'}]}),
    };
    const callback = jest.fn();
    const input = React.createRef();
    render(
        <ChannelsInput
            ref={input}
            actions={actions}
            publicOnly={true}
        />,
        container,
    );
    await act(async () => {
        input.current.searchChannels('test', callback);
        jest.runAllTimers();
        await Promise.resolve();
    });

    expect(callback).toHaveBeenCalledWith([expect.objectContaining({id: 'public'})]);
    unmount(container);
    container.remove();
    jest.useRealTimers();
});

it('tolerates a channel whose team is missing from the current team page', async () => {
    jest.useFakeTimers();
    const container = document.createElement('div');
    document.body.appendChild(container);
    const actions = {
        searchChannels: jest.fn().mockResolvedValue({data: [{id: 'channel', type: 'O', team_id: 'old-team'}]}),
        getTeams: jest.fn().mockResolvedValue({data: []}),
    };
    const callback = jest.fn();
    const input = React.createRef();
    render(
        <ChannelsInput
            ref={input}
            actions={actions}
        />,
        container,
    );
    await act(async () => {
        input.current.searchChannels('test', callback);
        jest.runAllTimers();
        await Promise.resolve();
    });
    expect(callback).toHaveBeenCalledWith([expect.objectContaining({id: 'channel', team_display_name: 'old-team'})]);
    unmount(container);
    container.remove();
    jest.useRealTimers();
});

it('returns no options when the channel or team request rejects', async () => {
    jest.useFakeTimers();
    const consoleError = jest.spyOn(console, 'error').mockImplementation(() => null);
    const container = document.createElement('div');
    document.body.appendChild(container);
    const actions = {
        searchChannels: jest.fn().mockRejectedValue(new Error('network failure')),
        getTeams: jest.fn().mockResolvedValue({data: []}),
    };
    const callback = jest.fn();
    const input = React.createRef();
    render(
        <ChannelsInput
            ref={input}
            actions={actions}
        />,
        container,
    );
    await act(async () => {
        input.current.searchChannels('test', callback);
        jest.runAllTimers();
        await Promise.resolve();
        await Promise.resolve();
    });
    expect(callback).toHaveBeenCalledWith([]);
    expect(consoleError).toHaveBeenCalledWith(
        'Could not load channel selector options.',
        expect.objectContaining({message: 'network failure'}),
    );
    unmount(container);
    container.remove();
    consoleError.mockRestore();
    jest.useRealTimers();
});
