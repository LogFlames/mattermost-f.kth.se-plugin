import React, {act} from 'react';
import {getAllByRole} from '@testing-library/dom';
import {render, unmount} from 'test_utils/react_dom';

import TranslatorChannels, {validateTranslatorChannels} from './translator_channels';

jest.mock('react-redux', () => ({
    connect: () => (Component) => {
        const actions = {
            getChannel: async (id) => ({data: {id, team_id: 'team', display_name: id}}),
            getTeams: async () => ({data: [{id: 'team', display_name: 'Team'}]}),
            searchChannels: jest.fn(),
        };
        return (props) => (
            <Component
                {...props}
                actions={actions}
            />
        );
    },
}));

test('translator channel validation matches server name and channel-overlap rules', () => {
    expect(validateTranslatorChannels([
        {name: 'First', channel_ids: ['one', 'two'], delivery: 'reply'},
        {name: 'Second', channel_ids: ['one'], delivery: 'reply'},
    ])).toContain('duplicates a channel');
    expect(validateTranslatorChannels([
        {name: '  ', channel_ids: ['one'], delivery: 'reply'},
    ])).toContain('identifying name');
    expect(validateTranslatorChannels([
        {name: 'First', channel_ids: [' '], delivery: 'reply'},
    ])).toContain('empty channel');
});

test('saves mute auto-add independently per row as a boolean', async () => {
    const container = document.createElement('div');
    const onChange = jest.fn();
    const setSaveNeeded = jest.fn();
    const id = 'TranslatorBot_Custom_ChannelList';
    const rows = [
        {name: 'First', channel_ids: ['one'], delivery: 'reply', add_to_channel_ids: ['destination']},
        {name: 'Second', channel_ids: ['two'], delivery: 'reply', add_to_channel_ids: ['destination'], mute_added_channels: true},
    ];
    try {
        await act(async () => render(
            <TranslatorChannels
                id={id}
                value={rows}
                onChange={onChange}
                setSaveNeeded={setSaveNeeded}
            />,
            container,
        ));
        const [first, second] = getAllByRole(container, 'checkbox', {name: 'Mute auto-added channels'});
        expect(first.checked).toBe(false);
        expect(second.checked).toBe(true);
        await act(async () => second.click());
        await act(async () => first.click());
        expect(onChange).toHaveBeenLastCalledWith(id, [
            expect.objectContaining({...rows[0], mute_added_channels: true}),
            expect.objectContaining({...rows[1], mute_added_channels: false}),
        ]);
        expect(setSaveNeeded).toHaveBeenCalledTimes(2);
    } finally {
        unmount(container);
    }
});
