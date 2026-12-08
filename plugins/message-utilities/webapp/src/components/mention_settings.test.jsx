import React from 'react';
import ReactDOM from 'react-dom';
import {act, Simulate} from 'react-dom/test-utils';
import Client4 from 'mattermost-redux/client/client4';

import MentionOverrides from './mention_overrides';
import MentionLimits from './mention_limits';

jest.mock('mattermost-redux/client/client4');
jest.mock('../../../../../webapp/src/shared/components/admin_settings/inputs/channels_input', () => {
    /* eslint-disable react/prop-types */
    const MockChannelsInput = ({channels, onChange}) => (
        <div>
            <span data-testid='selected'>{channels.map((channel) => channel.id).join(',')}</span>
            <button
                data-testid='pick'
                onClick={() => onChange([{id: 'own', display_name: 'Own', team_id: 'a'}, {id: 'foreign', display_name: 'Foreign', team_id: 'b'}])}
            />
        </div>
    );
    return MockChannelsInput;
});

const teams = [{id: 'b', display_name: 'Beta'}, {id: 'a', display_name: 'Alpha'}, {id: 'c', display_name: 'Gone', delete_at: 5}];
let container;
let onChange;

beforeEach(() => {
    container = document.createElement('div');
    document.body.appendChild(container);
    onChange = jest.fn();
    Client4.mockImplementation(() => ({
        setUrl: jest.fn(),
        getTeams: jest.fn().mockResolvedValue(teams),
        getChannel: jest.fn().mockResolvedValue({id: 'own', display_name: 'Own', team_id: 'a'}),
    }));
});

afterEach(() => {
    ReactDOM.unmountComponentAtNode(container);
    container.remove();
});

const clickButton = (text) => Simulate.click(Array.from(container.querySelectorAll('button')).find((button) => button.textContent === text));

const mount = async (element) => {
    await act(async () => {
        ReactDOM.render(element, container);
    });
};

describe('MentionLimits', () => {
    const mountMentionLimits = (value) => mount(React.createElement(MentionLimits, {id: 'MentionLimits_Config', config: {}, onChange, value}));

    test('lists only teams that were added and marks overrides', async () => {
        await mountMentionLimits({teams: {a: {private: {user: 5}}, b: {}}});
        expect(container.querySelector('input[aria-label="Alpha Public Users"]')).not.toBeNull();
        expect(container.querySelector('input[aria-label="Beta Public Users"]')).not.toBeNull();
        expect(container.textContent.match(/Override/g)).toHaveLength(1);
        expect(container.textContent).toContain('Same as default');
        await mountMentionLimits({});
        expect(container.querySelector('input[aria-label="Alpha Public Users"]')).toBeNull();
    });

    test('adding a team lists it without overrides, and only unlisted active teams are offered', async () => {
        await mountMentionLimits({defaults: {public: {user: 40}}, teams: {a: {}}});
        const select = container.querySelector('select[aria-label="Team to add"]');
        expect(Array.from(select.options).map((option) => option.textContent)).toEqual(['Select a team…', 'Beta']);
        select.value = 'b';
        Simulate.change(select);
        await act(async () => {
            clickButton('Add team');
        });
        expect(onChange).toHaveBeenCalledWith('MentionLimits_Config', {defaults: {public: {user: 40}}, teams: {a: {}, b: {}}});
    });

    test('inherited values are placeholders and edits and modes are emitted per configuration', async () => {
        await mountMentionLimits({defaults: {public: {user: 40}}, teams: {b: {}}});
        const input = container.querySelector('input[aria-label="Beta Public Users"]');
        expect(input.placeholder).toBe('40');
        expect(container.querySelector('input[aria-label="Beta Private Users"]').placeholder).toBe('30');
        input.value = '7';
        Simulate.change(input);
        expect(onChange).toHaveBeenLastCalledWith('MentionLimits_Config', {defaults: {public: {user: 40}}, teams: {b: {public: {user: 7}}}});
        const mode = container.querySelector('select[aria-label="Beta action"]');
        expect(mode.value).toBe('');
        mode.value = 'lock';
        Simulate.change(mode);
        expect(onChange).toHaveBeenLastCalledWith('MentionLimits_Config', {defaults: {public: {user: 40}}, teams: {b: {mode: 'lock'}}});
        const defaultMode = container.querySelector('select[aria-label="Default action"]');
        defaultMode.value = 'suggest';
        Simulate.change(defaultMode);
        expect(onChange).toHaveBeenLastCalledWith('MentionLimits_Config', {defaults: {mode: 'suggest', public: {user: 40}}, teams: {b: {}}});
    });

    test('removing a team, including an unknown one, delists it', async () => {
        await mountMentionLimits({teams: {z: {public: {user: 1}}}});
        expect(container.textContent).toContain('Unknown team (z)');
        Simulate.click(container.querySelector('button[aria-label="Remove Unknown team (z)"]'));
        expect(onChange).toHaveBeenCalledWith('MentionLimits_Config', {defaults: {}, teams: {}});
    });
});

describe('MentionOverrides', () => {
    const mountMentionOverrides = (value) => mount(React.createElement(MentionOverrides, {id: 'MentionOverrides_Config', config: {}, onChange, value}));
    const entry = (extra = {}) => ({team_id: 'a', include_default_channels: false, channel_ids: [], exempt: 'none', mode: 'reject', ...extra});

    test('lists only added teams', async () => {
        await mountMentionOverrides([entry()]);
        expect(container.querySelector('select[aria-label="Exempt roles for Alpha selection 1"]')).not.toBeNull();
        expect(container.querySelector('select[aria-label="Exempt roles for Beta selection 1"]')).toBeNull();
    });

    test('adding a team creates an entry with defaults', async () => {
        await mountMentionOverrides([]);
        const select = container.querySelector('select[aria-label="Team to add"]');
        select.value = 'b';
        Simulate.change(select);
        await act(async () => {
            clickButton('Add team');
        });
        expect(onChange).toHaveBeenCalledWith('MentionOverrides_Config', [{...entry({team_id: 'b'})}]);
    });

    test('exempt level and action are stored per team', async () => {
        await mountMentionOverrides([entry(), entry({team_id: 'b'})]);
        const exempt = container.querySelector('select[aria-label="Exempt roles for Alpha selection 1"]');
        exempt.value = 'team_admin';
        Simulate.change(exempt);
        expect(onChange).toHaveBeenLastCalledWith('MentionOverrides_Config', [entry({exempt: 'team_admin'}), entry({team_id: 'b'})]);
        const mode = container.querySelector('select[aria-label="Action for Beta selection 1"]');
        mode.value = 'suggest';
        Simulate.change(mode);
        expect(onChange).toHaveBeenLastCalledWith('MentionOverrides_Config', [entry(), entry({team_id: 'b', mode: 'suggest'})]);
    });

    test('foreign channels are rejected and teams can be removed', async () => {
        await mountMentionOverrides([entry({channel_ids: ['own']})]);
        Simulate.click(container.querySelectorAll('[data-testid=pick]')[0]);
        expect(onChange).toHaveBeenLastCalledWith('MentionOverrides_Config', [entry({channel_ids: ['own']})]);
        expect(container.textContent).toContain('Only channels in Alpha');
        clickButton('Remove');
        expect(onChange).toHaveBeenLastCalledWith('MentionOverrides_Config', []);
    });

    test('supports independent selections and prevents duplicate channels', async () => {
        const first = entry({include_default_channels: true, channel_ids: ['own']});
        const second = entry({mode: 'allow'});
        await mountMentionOverrides([first]);
        clickButton('Add selection');
        expect(onChange).toHaveBeenLastCalledWith('MentionOverrides_Config', [first, entry()]);
        await mountMentionOverrides([first, second]);
        expect(container.querySelectorAll('input[type=checkbox]')).toHaveLength(1);
        expect(container.querySelector('select[aria-label="Action for Alpha selection 2"]').value).toBe('allow');
        Simulate.click(container.querySelectorAll('[data-testid=pick]')[1]);
        expect(onChange).toHaveBeenLastCalledWith('MentionOverrides_Config', [first, second]);
        expect(container.textContent).toContain('not in another selection');
        Simulate.click(Array.from(container.querySelectorAll('button')).find((button) => button.textContent === 'Remove'));
        expect(onChange).toHaveBeenLastCalledWith('MentionOverrides_Config', [second]);
    });
});
