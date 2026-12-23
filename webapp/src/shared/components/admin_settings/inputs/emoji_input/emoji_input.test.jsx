import React, {act} from 'react';
import AsyncSelect from 'react-select/async';
import AsyncCreatableSelect from 'react-select/async-creatable';

import {render, unmount} from 'test_utils/react_dom';

import EmojiInput from './emoji_input';

jest.mock('react-select/async', () => jest.fn(() => null));
jest.mock('react-select/async-creatable', () => jest.fn(() => null));

const lastProps = (Component) => Component.mock.calls[Component.mock.calls.length - 1][0];

test('loads custom emoji previews and emits a selected name rather than an ID', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const saved = {id: 'saved-id', name: 'saved'};
    const next = {id: 'next-id', name: 'next'};
    const actions = {
        getCustomEmojiByName: jest.fn().mockResolvedValue({data: saved}),
        getCustomEmojis: jest.fn().mockResolvedValue({data: [next]}),
        searchCustomEmojis: jest.fn().mockResolvedValue({data: [next]}),
    };
    const onChange = jest.fn();
    try {
        await act(async () => render(
            <EmojiInput
                value='saved'
                actions={actions}
                onChange={onChange}
            />,
            container,
        ));
        const props = lastProps(AsyncCreatableSelect);
        expect(props.value).toEqual(saved);
        await act(async () => expect(await props.loadOptions('')).toEqual([next]));
        expect(actions.getCustomEmojis).toHaveBeenCalledWith(0, 50, 'name');
        await act(async () => expect(await props.loadOptions(':next:')).toEqual([next]));
        expect(actions.searchCustomEmojis).toHaveBeenCalledWith('next');
        const label = props.formatOptionLabel(next);
        expect(label.props.children[0].props.src).toContain('next-id/image');
        expect(props.getOptionLabel(next)).toBe(':next:');
        await act(async () => props.onChange(next));
        expect(onChange).toHaveBeenLastCalledWith('next');
        expect(props.isValidNewOption('eyes')).toBe(true);
        expect(props.isValidNewOption(':eyes:')).toBe(true);
        expect(props.isValidNewOption(':eyes')).toBe(false);
        await act(async () => props.onChange(props.getNewOptionData(':eyes:', 'Use :eyes:')));
        expect(onChange).toHaveBeenLastCalledWith('eyes');
        await act(async () => lastProps(AsyncCreatableSelect).onChange(null));
        expect(onChange).toHaveBeenLastCalledWith('');
    } finally {
        unmount(container);
        container.remove();
    }
});

test('supports colon-formatted multi-selections and standard emoji names without lookup warnings', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const actions = {
        getCustomEmojiByName: jest.fn().mockResolvedValue({error: {status_code: 404}}),
        getCustomEmojis: jest.fn().mockResolvedValue({data: []}),
        searchCustomEmojis: jest.fn().mockResolvedValue({data: []}),
    };
    const onChange = jest.fn();
    try {
        await act(async () => render(
            <EmojiInput
                value={[':wave:']}
                actions={actions}
                onChange={onChange}
                isMulti={true}
                withColons={true}
            />,
            container,
        ));
        const props = lastProps(AsyncCreatableSelect);
        expect(props.value).toEqual([{name: 'wave'}]);
        expect(container.querySelector('[role="alert"]')).toBeNull();
        expect(props.isValidNewOption(':eyes:')).toBe(true);
        expect(props.isValidNewOption('eyes')).toBe(true);
        expect(props.isValidNewOption(':two words:')).toBe(false);
        expect(props.isValidNewOption(':wave:', props.value)).toBe(false);
        const nameOption = props.getNewOptionData(':eyes:', props.formatCreateLabel(':eyes:'));
        expect(props.getOptionLabel(nameOption)).toBe('Use :eyes:');
        await act(async () => props.onChange([{id: 'custom-id', name: 'custom'}, nameOption]));
        expect(onChange).toHaveBeenLastCalledWith([':custom:', ':eyes:']);
    } finally {
        unmount(container);
        container.remove();
    }
});

test('failed custom emoji lookup and search preserve saved names and show safe errors', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const actions = {
        getCustomEmojiByName: jest.fn().mockResolvedValue({error: {status_code: 404}}),
        getCustomEmojis: jest.fn().mockResolvedValue({error: new Error('Private diagnostics')}),
        searchCustomEmojis: jest.fn().mockRejectedValue(new Error('Private diagnostics')),
    };
    const onChange = jest.fn();
    try {
        await act(async () => render(
            <EmojiInput
                value='saved'
                actions={actions}
                onChange={onChange}
                customOnly={true}
            />,
            container,
        ));
        expect(lastProps(AsyncSelect).value).toEqual({name: 'saved'});
        expect(container.querySelector('[role="alert"]').textContent).toContain('name is preserved');
        await act(async () => expect(await lastProps(AsyncSelect).loadOptions('search')).toEqual([]));
        expect(onChange).not.toHaveBeenCalled();
        expect(lastProps(AsyncSelect).value).toEqual({name: 'saved'});
        expect(container.textContent).not.toContain('Private diagnostics');
    } finally {
        unmount(container);
        container.remove();
    }
});
