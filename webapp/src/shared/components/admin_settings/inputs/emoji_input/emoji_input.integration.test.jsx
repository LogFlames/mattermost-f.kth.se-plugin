import React, {act} from 'react';
import {fireEvent, getByRole, waitFor} from '@testing-library/dom';

import {render, unmount} from 'test_utils/react_dom';

import EmojiInput from './emoji_input';

test.each([
    {isMulti: false, withColons: false, input: ':future_emoji:', expected: 'future_emoji'},
    {isMulti: false, withColons: true, input: 'future_emoji', expected: ':future_emoji:'},
    {isMulti: true, withColons: false, input: ':future_emoji:', expected: ['future_emoji']},
    {isMulti: true, withColons: true, input: 'future_emoji', expected: [':future_emoji:']},
])('uses an entered emoji name in single and multi-select modes', async ({isMulti, withColons, input, expected}) => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const actions = {
        getCustomEmojiByName: jest.fn().mockResolvedValue({error: {status_code: 404}}),
        getCustomEmojis: jest.fn().mockResolvedValue({data: []}),
        searchCustomEmojis: jest.fn(() => new Promise(jest.fn())),
    };
    const onChange = jest.fn();
    try {
        await act(async () => render(
            <EmojiInput
                value={isMulti ? [] : ''}
                actions={actions}
                onChange={onChange}
                placeholder='Publishing emoji'
                isMulti={isMulti}
                withColons={withColons}
            />,
            container,
        ));
        await act(async () => fireEvent.change(container.querySelector('input'), {target: {value: input}}));
        const option = await waitFor(() => getByRole(document.body, 'option', {name: `Use ${input}`}));
        await act(async () => fireEvent.click(option));
        expect(onChange).toHaveBeenLastCalledWith(expected);
    } finally {
        unmount(container);
        container.remove();
    }
});
