import React from 'react';
import ReactDOM from 'react-dom';
import {act} from 'react-dom/test-utils';
import CreatableSelect from 'react-select/creatable';

import createMatrixSetting from './matrix_setting_factory';

jest.mock('react-redux', () => ({
    connect: () => (Component) => {
        const actions = {};
        return (props) => (
            <Component
                {...props}
                actions={actions}
            />
        );
    },
}));

jest.mock('react-select/creatable', () => jest.fn(() => null));

const containers = [];

afterEach(() => {
    for (const container of containers) {
        act(() => {
            ReactDOM.unmountComponentAtNode(container);
        });
        container.remove();
    }
    containers.length = 0;
});

const fields = [
    {name: 'alias', type: 'string'},
    {name: 'group', type: 'string'},
];

const render = async (options, value) => {
    const Setting = createMatrixSetting({title: 'Test', fields, ...options});
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    await act(async () => {
        ReactDOM.render(
            <Setting
                id='setting'
                onChange={jest.fn()}
                setSaveNeeded={jest.fn()}
                value={value}
            />,
            container,
        );
        await Promise.resolve();
    });
    return container;
};

const aliases = (container) => Array.from(container.querySelectorAll('input')).map((input) => input.value).filter((_, i) => i % 2 === 0);

const entries = [{alias: 'b', group: '1'}, {alias: 'a', group: '2'}, {alias: 'c', group: '0'}];

test('keeps entry order unless sorting is enabled', async () => {
    expect(aliases(await render({}, entries))).toEqual(['b', 'a', 'c']);
});

test('sorts entries by field order, named fields or a comparator', async () => {
    expect(aliases(await render({sort: true}, entries))).toEqual(['a', 'b', 'c']);
    expect(aliases(await render({sort: ['group']}, entries))).toEqual(['c', 'b', 'a']);
    expect(aliases(await render({sort: (a, b) => b.alias.localeCompare(a.alias)}, entries))).toEqual(['c', 'b', 'a']);
});

test('scrolls vertically past the default or overridden maximum height', async () => {
    const scroller = (container) => container.querySelector('div[style*="overflow"]');
    expect(scroller(await render({}, entries)).style.maxHeight).toBe('70vh');
    expect(scroller(await render({maxHeight: '300px'}, entries)).style.maxHeight).toBe('300px');
});

test('multi-string fields reject whitespace and emit selected strings', async () => {
    const Setting = createMatrixSetting({fields: [{name: 'emojis', type: 'strings'}]});
    const onChange = jest.fn();
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    await act(async () => {
        ReactDOM.render(
            <Setting
                id='setting'
                value={[{emojis: ['wave']}]}
                onChange={onChange}
                setSaveNeeded={jest.fn()}
            />,
            container,
        );
    });
    const props = CreatableSelect.mock.calls[CreatableSelect.mock.calls.length - 1][0];
    expect(props.value).toEqual([{value: 'wave', label: 'wave'}]);
    expect(props.isValidNewOption('heart')).toBe(true);
    expect(props.isValidNewOption('two words')).toBe(false);
    expect(props.isValidNewOption('with\ttab')).toBe(false);
    expect(props.isValidNewOption('wave')).toBe(false);
    await act(async () => {
        props.onChange([{value: 'wave'}, {value: 'heart'}]);
    });
    expect(onChange).toHaveBeenLastCalledWith('setting', [{emojis: ['wave', 'heart']}]);
});
