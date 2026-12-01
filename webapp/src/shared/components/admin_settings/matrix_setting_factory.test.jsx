import React from 'react';
import ReactDOM from 'react-dom';
import {act} from 'react-dom/test-utils';

import createMatrixSetting from './matrix_setting_factory';

jest.mock('react-redux', () => ({
    connect: () => (Component) => Component,
}));

const fields = [
    {name: 'alias', type: 'string'},
    {name: 'group', type: 'string'},
];

const render = (options, value) => {
    const Setting = createMatrixSetting({title: 'Test', fields, ...options});
    const container = document.createElement('div');
    document.body.appendChild(container);
    act(() => {
        ReactDOM.render(
            <Setting
                id='setting'
                onChange={jest.fn()}
                setSaveNeeded={jest.fn()}
                value={value}
            />,
            container,
        );
    });
    return container;
};

const aliases = (container) => Array.from(container.querySelectorAll('input')).map((input) => input.value).filter((_, i) => i % 2 === 0);

const entries = [{alias: 'b', group: '1'}, {alias: 'a', group: '2'}, {alias: 'c', group: '0'}];

test('keeps entry order unless sorting is enabled', () => {
    expect(aliases(render({}, entries))).toEqual(['b', 'a', 'c']);
});

test('sorts entries by field order, named fields or a comparator', () => {
    expect(aliases(render({sort: true}, entries))).toEqual(['a', 'b', 'c']);
    expect(aliases(render({sort: ['group']}, entries))).toEqual(['c', 'b', 'a']);
    expect(aliases(render({sort: (a, b) => b.alias.localeCompare(a.alias)}, entries))).toEqual(['c', 'b', 'a']);
});

test('scrolls vertically past the default or overridden maximum height', () => {
    const scroller = (container) => container.querySelector('div[style*="overflow"]');
    expect(scroller(render({}, entries)).style.maxHeight).toBe('70vh');
    expect(scroller(render({maxHeight: '300px'}, entries)).style.maxHeight).toBe('300px');
});
