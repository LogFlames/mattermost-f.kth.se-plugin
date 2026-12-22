import React, {act} from 'react';
import {render, unmount} from 'test_utils/react_dom';
import {fireEvent} from '@testing-library/dom';
import {Client4} from 'mattermost-redux/client';

import MentionLimits from './mention_limits';

jest.mock('mattermost-redux/client', () => ({
    Client4: {
        setUrl: jest.fn(),
        getUrl: jest.fn(),
        doFetch: jest.fn(),
        getTeams: jest.fn(),
    },
}));

const teams = [{id: 'b', display_name: 'Beta'}, {id: 'a', display_name: 'Alpha'}, {id: 'c', display_name: 'Gone', delete_at: 5}];
let container;
let onChange;

beforeEach(() => {
    container = document.createElement('div');
    document.body.appendChild(container);
    onChange = jest.fn();
    Client4.setUrl.mockReset();
    Client4.getTeams.mockResolvedValue(teams);
});

afterEach(() => {
    unmount(container);
    container.remove();
});

const mount = async (value) => {
    await act(async () => {
        render(
            <MentionLimits
                id='MentionLimits_Config'
                config={{}}
                onChange={onChange}
                value={value}
            />,
            container,
        );
    });
};

test('shows defaults and inherited per-team thresholds', async () => {
    await mount({defaults: {require_lock: {private: {user: 40}}}, teams: {a: {}}});
    expect(container.querySelector('input[aria-label="Default Require lock Public Users"]').placeholder).toBe('30');
    expect(container.querySelector('input[aria-label="Default Deny Private Users"]').placeholder).toBe('100');
    expect(container.querySelector('input[aria-label="Default Deny Public Users"]').placeholder).toBe('30');
    expect(container.querySelector('input[aria-label="Alpha Require lock Private Users"]').placeholder).toBe('40');
    expect(container.querySelector('select[aria-label="Default automatic unfollow"]').selectedOptions[0].textContent).toBe('On (default)');
    expect(container.querySelector('select[aria-label="Alpha automatic unfollow"]').selectedOptions[0].textContent).toBe('Use default');
});

test('edits thresholds and automatic unfollow independently per team', async () => {
    const defaults = {require_lock: {private: {user: 40}}};
    await mount({defaults, teams: {a: {}}});
    const input = container.querySelector('input[aria-label="Alpha Deny Private Users"]');
    fireEvent.change(input, {target: {value: '80'}});
    expect(onChange).toHaveBeenLastCalledWith('MentionLimits_Config', {defaults, teams: {a: {deny: {private: {user: 80}}}}});
    const toggle = container.querySelector('select[aria-label="Alpha automatic unfollow"]');
    fireEvent.change(toggle, {target: {value: 'false'}});
    expect(onChange).toHaveBeenLastCalledWith('MentionLimits_Config', {defaults, teams: {a: {auto_unfollow: false}}});
});

test('warns about inverted limits but permits equal limits', async () => {
    await mount({defaults: {require_lock: {private: {user: 100}}}});
    expect(container.textContent).not.toContain('must not exceed');
    await mount({defaults: {require_lock: {private: {user: 101}}}});
    expect(container.textContent).toContain('Require-lock must not exceed deny');
    await mount({defaults: {require_lock: {private: {user: -1}}}});
    expect(container.textContent).toContain('Require-lock must not exceed deny');
});

test('adds and removes teams', async () => {
    await mount({teams: {a: {}}});
    const select = container.querySelector('select[aria-label="Team to add"]');
    expect(Array.from(select.options).map((option) => option.textContent)).toEqual(['Select a team…', 'Beta']);
    act(() => fireEvent.change(select, {target: {value: 'b'}}));
    const addButton = Array.from(container.querySelectorAll('button')).find((button) => button.textContent === 'Add team');
    await act(async () => fireEvent.click(addButton));
    expect(onChange).toHaveBeenLastCalledWith('MentionLimits_Config', {defaults: {}, teams: {a: {}, b: {}}});
    fireEvent.click(container.querySelector('button[aria-label="Remove Alpha"]'));
    expect(onChange).toHaveBeenLastCalledWith('MentionLimits_Config', {defaults: {}, teams: {}});
});

test('removes an empty team override after its last setting is cleared', async () => {
    await mount({defaults: {}, teams: {a: {deny: {private: {user: 80}}}}});
    fireEvent.change(container.querySelector('input[aria-label="Alpha Deny Private Users"]'), {target: {value: ''}});
    expect(onChange).toHaveBeenLastCalledWith('MentionLimits_Config', {defaults: {}, teams: {}});
});
