import React, {act} from 'react';
import AsyncSelect from 'react-select/async';

import {render, unmount} from 'test_utils/react_dom';

import GroupsInput from './groups_input';

jest.mock('react-select/async', () => jest.fn(() => null));

test('searches active Mattermost groups and surfaces failures without losing selections', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const saved = {id: 'saved', name: 'saved-group', display_name: 'Saved'};
    const result = {id: 'next', name: 'next-group', display_name: 'Next'};
    const actions = {searchGroups: jest.fn().mockResolvedValueOnce({data: [result]}).mockResolvedValueOnce({error: new Error('Sensitive diagnostics')})};
    try {
        await act(async () => render(
            <GroupsInput
                groups={[saved]}
                actions={actions}
                onChange={jest.fn()}
                placeholder='Groups'
                isMulti={true}
            />, container,
        ));
        let props = AsyncSelect.mock.calls[AsyncSelect.mock.calls.length - 1][0];
        expect(props.getOptionLabel(saved)).toBe('@saved-group');
        expect(props.getOptionLabel(result)).toBe('@next-group');
        expect(props.getOptionLabel({id: 'unnamed', display_name: 'Unnamed'})).toBe('Unnamed');
        expect(props.getOptionLabel('missing')).toBe('Unavailable group (missing)');
        await act(async () => expect(await props.loadOptions('next')).toEqual([result]));
        expect(actions.searchGroups).toHaveBeenCalledWith({q: 'next', filter_archived: false, page: 0, per_page: 50});
        await act(async () => expect(await props.loadOptions('fail')).toEqual([]));
        expect(container.querySelector('[role="alert"]').textContent).toContain('Could not search');
        expect(container.textContent).not.toContain('Sensitive diagnostics');
        props = AsyncSelect.mock.calls[AsyncSelect.mock.calls.length - 1][0];
        expect(props.value).toEqual([saved]);
    } finally {
        unmount(container);
        container.remove();
    }
});
