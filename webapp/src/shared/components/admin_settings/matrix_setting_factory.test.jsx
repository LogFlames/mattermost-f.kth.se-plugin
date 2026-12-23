import React, {act} from 'react';

import CreatableSelect from 'react-select/creatable';
import AsyncSelect from 'react-select/async';
import {fireEvent} from '@testing-library/dom';

import {render, unmount} from 'test_utils/react_dom';

import createMatrixSetting from './matrix_setting_factory';

jest.mock('react-redux', () => ({
    connect: () => (Component) => {
        const actions = {
            getChannel: async (id) => (id === 'unfetchable' ? {error: new Error('nope')} : {data: {id, team_id: 'team', display_name: 'Long destination channel'}}),
            getTeams: async () => ({data: [{id: 'team', display_name: 'Example team'}]}),
            getTeam: async (id) => ({data: {id, display_name: 'Long team name'}}),
            getProfilesByIds: async (ids) => ({data: ids.map((id) => ({id, username: 'long_username'}))}),
            searchChannels: jest.fn(),
            searchTeams: jest.fn(),
            searchProfiles: jest.fn(),
            getGroup: async (id) => (id === 'unfetchable' ? {error: new Error('nope')} : {data: {id, display_name: 'Example group'}}),
            searchGroups: jest.fn(),
        };
        return (props) => (
            <Component
                {...props}
                actions={actions}
            />
        );
    },
}));

jest.mock('react-select/creatable', () => jest.fn(() => null));
jest.mock('react-select/async', () => jest.fn(() => null));

const containers = [];

test('group fields hydrate labels, emit IDs and preserve unavailable selections', async () => {
    const Setting = createMatrixSetting({fields: [
        {name: 'groups', type: 'groups', placeholder: 'Choose groups'},
        {name: 'missing', type: 'group', placeholder: 'Missing group'},
    ]});
    const onChange = jest.fn();
    const log = jest.spyOn(console, 'error').mockImplementation(jest.fn());
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    try {
        await act(async () => {
            render(
                <Setting
                    id='groups'
                    value={[{groups: ['saved'], missing: 'unfetchable'}]}
                    onChange={onChange}
                    setSaveNeeded={jest.fn()}
                />,
                container,
            );
        });
        const selectors = AsyncSelect.mock.calls.map(([props]) => props);
        const groups = selectors.filter(({placeholder}) => placeholder === 'Choose groups').pop();
        expect(groups.value).toEqual([{id: 'saved', display_name: 'Example group'}]);
        expect(container.textContent).toContain('Its ID is preserved');
        expect(log).toHaveBeenCalled();
        await act(async () => groups.onChange([{id: 'next', display_name: 'Next'}]));
        expect(onChange).toHaveBeenLastCalledWith('groups', [{groups: ['next'], missing: 'unfetchable'}]);
    } finally {
        log.mockRestore();
    }
});

afterEach(() => {
    for (const container of containers) {
        act(() => {
            unmount(container);
        });
        container.remove();
    }
    containers.length = 0;
});

const fields = [
    {name: 'alias', type: 'string'},
    {name: 'group', type: 'string'},
];

const renderSetting = async (options, value) => {
    const Setting = createMatrixSetting({title: 'Test', fields, ...options});
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    await act(async () => {
        render(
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
    expect(aliases(await renderSetting({}, entries))).toEqual(['b', 'a', 'c']);
});

test('sorts entries by field order, named fields or a comparator', async () => {
    expect(aliases(await renderSetting({sort: true}, entries))).toEqual(['a', 'b', 'c']);
    expect(aliases(await renderSetting({sort: ['group']}, entries))).toEqual(['c', 'b', 'a']);
    expect(aliases(await renderSetting({sort: (a, b) => b.alias.localeCompare(a.alias)}, entries))).toEqual(['c', 'b', 'a']);
});

test('scrolls vertically past the default or overridden maximum height', async () => {
    const scroller = (container) => container.querySelector('div[style*="overflow"]');
    expect(scroller(await renderSetting({}, entries)).style.maxHeight).toBe('70vh');
    expect(scroller(await renderSetting({maxHeight: '300px'}, entries)).style.maxHeight).toBe('300px');
});

test('explicit line breaks keep an entry editable and provide one delete control', async () => {
    const Setting = createMatrixSetting({fields: [
        {name: 'alias', type: 'string', breakAfter: true},
        {name: 'limit', type: 'int', breakAfter: true},
    ]});
    const onChange = jest.fn();
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    await act(async () => render(
        <Setting
            id='multiline'
            value={[{alias: 'first', limit: 10}]}
            onChange={onChange}
            setSaveNeeded={jest.fn()}
        />,
        container,
    ));
    const lines = container.querySelectorAll('div.row');
    expect(lines).toHaveLength(2);
    expect(lines[0].querySelector('input').getAttribute('aria-label')).toBe('alias');
    expect(lines[1].querySelector('input').getAttribute('aria-label')).toBe('limit');
    await act(async () => fireEvent.change(lines[1].querySelector('input'), {target: {value: '20'}}));
    expect(onChange).toHaveBeenLastCalledWith('multiline', [{alias: 'first', limit: 20}]);
    expect(container.querySelectorAll('button[aria-label="Remove row 0"]')).toHaveLength(1);
    await act(async () => fireEvent.click(lines[1].querySelector('button')));
    expect(onChange).toHaveBeenLastCalledWith('multiline', []);
});

test('preserves an empty numeric value and exposes accessible row controls', async () => {
    const onChange = jest.fn();
    const Setting = createMatrixSetting({fields: [{name: 'limit', label: 'Limit', type: 'number'}]});
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    await act(async () => {
        render(
            <Setting
                id='limits'
                value={[{limit: 10}]}
                onChange={onChange}
                setSaveNeeded={jest.fn()}
            />,
            container,
        );
    });
    const input = container.querySelector('input[type="number"]');
    expect(input.getAttribute('aria-label')).toBe('Limit');
    await act(async () => fireEvent.change(input, {target: {value: ''}}));
    expect(onChange).toHaveBeenCalledWith('limits', [{limit: ''}]);
    expect(container.querySelector('button[aria-label="Remove row 0"]')).not.toBeNull();
});

test('multi-string fields reject whitespace and emit selected strings', async () => {
    const Setting = createMatrixSetting({fields: [{name: 'emojis', type: 'strings'}]});
    const onChange = jest.fn();
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    await act(async () => {
        render(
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

test('selector cells size for placeholders, hydrated labels and typed text', async () => {
    const selectorFields = [
        {name: 'emojis', type: 'strings', placeholder: 'Choose emoji names'},
        {name: 'channels', type: 'channels', placeholder: 'Choose channels', className: 'custom-width'},
        {name: 'team', type: 'team', placeholder: 'Choose team'},
        {name: 'users', type: 'users', placeholder: 'Choose users'},
    ];
    const container = await renderSetting({fields: selectorFields}, [{
        emojis: [':long_emoji_name:'], channels: ['channel'], team: 'team', users: ['user'],
    }]);
    const measures = () => [...container.querySelectorAll('span[aria-hidden="true"]')].map((span) => span.textContent);
    expect(measures()).toEqual(expect.arrayContaining([
        'Choose emoji names', ':long_emoji_name:', 'Choose channels', 'Example team/Long destination channel',
        'Choose team', 'Long team name', 'Choose users', '@long_username',
    ]));
    const emojiGrid = [...container.querySelectorAll('span')].find((span) => span.textContent === 'Choose emoji names').parentElement;
    expect(emojiGrid.style.minWidth).toBe('220px');
    expect(emojiGrid.parentElement.style.flexShrink).toBe('0');
    expect(emojiGrid.parentElement.style.maxWidth).toBe('400px');
    expect(container.querySelector('.custom-width').style.width).toBe('');
    const stringSelector = CreatableSelect.mock.calls[CreatableSelect.mock.calls.length - 1][0];
    expect(stringSelector.styles.placeholder({})).toMatchObject({position: 'static', transform: 'none', overflowWrap: 'anywhere'});
    expect(stringSelector.styles.multiValueLabel({})).toMatchObject({whiteSpace: 'normal', overflowWrap: 'anywhere'});
    for (const placeholder of ['Choose channels', 'Choose team', 'Choose users']) {
        const selector = AsyncSelect.mock.calls.map(([props]) => props).find((props) => props.placeholder === placeholder);
        expect(selector.styles.placeholder({})).toMatchObject({position: 'static', transform: 'none', overflowWrap: 'anywhere'});
        expect(selector.styles.singleValue({})).toMatchObject({position: 'static', transform: 'none', overflowWrap: 'anywhere'});
    }
    await act(async () => {
        stringSelector.onInputChange(':currently_typing_a_long_emoji:');
    });
    expect(measures()).toContain(':currently_typing_a_long_emoji:');
    const channelSelector = AsyncSelect.mock.calls.map(([props]) => props).find((props) => props.placeholder === 'Choose channels');
    await act(async () => {
        channelSelector.onInputChange('a long channel search');
    });
    expect(measures()).toContain('a long channel search');
});

test('keeps every selected channel when saved ids are re-hydrated', async () => {
    const Setting = createMatrixSetting({fields: [{name: 'channel_ids', type: 'channels', placeholder: 'Pick'}]});
    const Harness = () => {
        const [value, setValue] = React.useState([{channel_ids: []}]);
        return (
            <Setting
                id='setting'
                value={value}
                onChange={(id, next) => setValue(next)}
                setSaveNeeded={jest.fn()}
            />
        );
    };
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    await act(async () => {
        render(<Harness/>, container);
    });
    const selector = () => AsyncSelect.mock.calls[AsyncSelect.mock.calls.length - 1][0];
    const channel = (id) => ({id, team_id: 'team', display_name: id, team_display_name: 'Example team'});
    await act(async () => {
        selector().onChange([channel('first')]);
    });
    await act(async () => {
        selector().onChange([channel('first'), channel('unfetchable')]);
    });
    await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 20));
    });
    expect(selector().value.map((item) => item.id)).toEqual(['first', 'unfetchable']);
});

test('editing one field preserves saved unavailable channels and a hydrated single team', async () => {
    const Setting = createMatrixSetting({fields: [
        {name: 'alias', type: 'string'},
        {name: 'channels', type: 'channels'},
        {name: 'team', type: 'team'},
    ]});
    const onChange = jest.fn();
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    await act(async () => {
        render(
            <Setting
                id='setting'
                value={[{alias: 'old', channels: ['unfetchable', 'channel'], team: 'team'}]}
                onChange={onChange}
                setSaveNeeded={jest.fn()}
            />,
            container,
        );
    });
    await act(async () => fireEvent.change(container.querySelector('input'), {target: {value: 'new'}}));
    expect(onChange).toHaveBeenLastCalledWith('setting', [{alias: 'new', channels: ['unfetchable', 'channel'], team: 'team'}]);
});
