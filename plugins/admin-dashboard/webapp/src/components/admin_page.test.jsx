import React, {act} from 'react';
import {render, unmount} from 'test_utils/react_dom';
import {fireEvent} from '@testing-library/dom';
import {Client4} from 'mattermost-redux/client';

import {AdminPage} from './admin_page';

jest.mock('mattermost-redux/client', () => ({
    Client4: {
        setUrl: jest.fn(),
        getUrl: jest.fn(),
        doFetch: jest.fn(),
        getTeams: jest.fn(),
        getPluginStatuses: jest.fn(),
    },
}));

function mockPicker(selection) {
    // eslint-disable-next-line global-require
    const {createElement} = require('react');

    // eslint-disable-next-line react/prop-types
    return ({id, onChange}) => createElement('button', {type: 'button', id, onClick: () => onChange(selection)}, `Pick ${id}`);
}
jest.mock('../../../../../webapp/src/shared/components/admin_settings/inputs/teams_input', () => mockPicker([{id: 'other', display_name: 'Other'}]));
jest.mock('../../../../../webapp/src/shared/components/admin_settings/inputs/channels_input', () => mockPicker([{id: 'secret', display_name: 'Secret', team_display_name: 'Fysiksektionen', type: 'P'}]));

let container;
let request;
let preview;
let applyResult;

const ownerActions = {
    general: ['mass_add', 'post_search', 'town_square_switch', 'team_rename', 'reaction_backfill'],
    'default-channels': ['categories', 'default_set', 'default_unset', 'default_backfill'],
    keycloak: ['international_onboarding', 'keycloak_new_user', 'keycloak_inspect', 'keycloak_reset_password', 'keycloak_ban', 'keycloak_delete', 'keycloak_migrate_keycloak'],
    'google-groups': ['google_group_add', 'google_team_removal'],
    digest: ['digest_test', 'digest_clear_coverage'],
};

function button(text, scope = '') {
    return Array.from(container.querySelectorAll(`${scope} button`)).find((entry) => entry.textContent.startsWith(text));
}

function change(selector, value) {
    act(() => {
        const field = container.querySelector(selector);
        fireEvent.change(field, {target: {value}});
    });
}

async function generate() {
    await act(async () => fireEvent.submit(container.querySelector('form')));
}

async function openDashboard() {
    await act(async () => {
        render(
            <AdminPage
                currentUserID='admin'
                systemAdmin={true}
            />,
            container,
        );
    });
}

beforeEach(async () => {
    container = document.createElement('div');
    document.body.appendChild(container);
    preview = {
        id: 'preview-id',
        expires_at: Date.now() + 300000,
        summary: 'Move channels to their default categories.',
        warnings: ['Overrides Favorites.'],
        changes: Array.from({length: 26}, (_, index) => ({kind: 'category', user_id: `user-${index}`, username: `member-${index}`, channel_id: 'news', channel: 'News', before: 'Favorites', after: 'Reception'})),
    };
    applyResult = {completed: 0, queued: 26, failed: 0, message: 'Reviewed category moves queued in the background.'};
    request = jest.fn(async (url) => {
        if (url.endsWith('/capabilities')) {
            const owner = url.match(/\.([^./]+)\/admin\/capabilities$/)[1];
            return {version: 1, actions: ownerActions[owner]};
        }
        if (url.endsWith('/admin/status')) {
            if (url.includes('.digest/')) {
                return {version: 1, items: [{label: 'Configuration', value: 'Invalid settings', level: 'error', detail: 'Set a Mistral API key.'}]};
            }
            throw Object.assign(new Error('Not found'), {status_code: 404});
        }
        if (url.includes('/options')) {
            return {system_admin: true, reaction_rules: [{value: 'all', label: 'All entries'}, {value: '1', label: 'Post abc · :wave: → Welcome'}], teams: [{id: 'team', name: 'Fysiksektionen', can_manage: true}], channels: [{id: 'news', name: 'News', category: 'Reception', can_add: true, is_default: false}]};
        }
        if (url.endsWith('/preview')) {
            return preview;
        }
        return applyResult;
    });
    Client4.setUrl.mockReset();
    Client4.getUrl.mockReturnValue('');
    Client4.doFetch.mockImplementation(request);
    Client4.getPluginStatuses.mockResolvedValue([
        {plugin_id: 'se.fysiksektionen.mattermost.digest', state: 2, version: '1.2.3'},
        {plugin_id: 'se.fysiksektionen.mattermost.general', state: 2, version: '1.0.0'},
        {plugin_id: 'se.fysiksektionen.mattermost.translator', state: 1, version: '1.0.0'},
    ]);
    window.history.replaceState(null, '', '/plug/admin');
    await openDashboard();
});

afterEach(() => {
    act(() => {
        unmount(container);
    });
    container.remove();
});

it('hides the dashboard and discards reviewed changes when system admin access is removed', async () => {
    await act(async () => button('Sync categories').click());
    await generate();
    expect(request.mock.calls.find(([url]) => url.endsWith('/preview'))[0]).toContain('/plugins/se.fysiksektionen.mattermost.default-channels/admin/');
    expect(container.querySelector('[aria-label="Change preview"]')).not.toBe(null);
    request.mockClear();
    await act(async () => {
        render(
            <AdminPage
                currentUserID='admin'
                systemAdmin={false}
            />,
            container,
        );
    });
    expect(container.querySelector('[role=alert]').textContent).toBe('Only system admins can access the admin dashboard.');
    expect(container.querySelector('nav, form, button, input, select')).toBe(null);
    expect(container.querySelector('[aria-label="Change preview"]')).toBe(null);
    expect(request).not.toHaveBeenCalled();
    await act(async () => {
        render(
            <AdminPage
                currentUserID='admin'
                systemAdmin={true}
            />,
            container,
        );
    });
    expect(container.querySelector('form')).not.toBe(null);
    expect(container.querySelector('[aria-label="Change preview"]')).toBe(null);
});

it('requires explicit review, supports paging and search, and clears the preview after a scope edit', async () => {
    await act(async () => button('Sync categories').click());
    await generate();
    expect(container.querySelectorAll('tbody tr')).toHaveLength(25);
    expect(button('Apply reviewed').disabled).toBe(true);
    expect(document.activeElement.textContent).toBe('26 proposed changes');
    act(() => button('Next').click());
    expect(container.querySelector('tbody').textContent).toContain('@member-25');
    change('#admin-search', 'member-17');
    expect(container.querySelectorAll('tbody tr')).toHaveLength(1);
    expect(container.querySelector('tbody').textContent).toContain('@member-17');
    act(() => container.querySelector('input[type=checkbox]').click());
    expect(button('Apply reviewed').disabled).toBe(false);
    change('#admin-channel', 'news');
    expect(container.querySelector('[aria-label="Change preview"]')).toBe(null);
    expect(request.mock.calls.filter(([url]) => url.endsWith('/execute'))).toHaveLength(0);
    await generate();
    expect(button('Apply reviewed').disabled).toBe(true);
    act(() => container.querySelector('input[type=checkbox]').click());
    await act(async () => button('Apply reviewed').click());
    expect(container.querySelector('[role=status]').textContent).toContain('queued in the background');
    expect(container.textContent).toContain('0 completed · 26 queued · 0 failed');
    expect(button('Apply reviewed')).toBeFalsy();
});

it('reports inline actions as completed instead of merely accepted', async () => {
    await act(async () => button('Sync categories').click());
    applyResult = {completed: 1, queued: 0, failed: 0, message: 'International channel synchronization completed.'};
    await generate();
    act(() => container.querySelector('input[type=checkbox]').click());
    await act(async () => button('Apply reviewed').click());
    expect(container.querySelector('[aria-label="Action result"] h2').textContent).toBe('Completed');
    expect(container.querySelector('[role=status]').textContent).toContain('completed');
    expect(container.textContent).toContain('1 completed · 0 queued · 0 failed');
});

it('does not allow expired previews or hide a stale-state rejection', async () => {
    await act(async () => button('Sync categories').click());
    preview.expires_at = Date.now() - 1000;
    await generate();
    expect(button('Apply reviewed').disabled).toBe(true);
    expect(container.textContent).toContain('Preview expired.');
    preview.expires_at = Date.now() + 300000;
    await generate();
    act(() => container.querySelector('input[type=checkbox]').click());
    request.mockRejectedValueOnce(new Error('The affected state changed. Nothing was applied. Generate a new preview.'));
    await act(async () => button('Apply reviewed').click());
    expect(container.querySelector('[role=alert]').textContent).toContain('state changed');
    expect(button('Apply reviewed')).toBeFalsy();
});

it('asks for a temporary password only after previewing a Keycloak account', async () => {
    await act(async () => button('Create Keycloak account').click());
    for (const [field, value] of Object.entries({email: 'test@example.org', username: 'test-user', first_name: 'Test', last_name: 'User'})) {
        change(`#admin-${field}`, value);
    }
    expect(container.querySelector('input[type=password]')).toBe(null);
    preview.changes = [{kind: 'create_account', username: 'test-user', before: 'No account', after: 'Test User · test@example.org'}];
    await generate();
    const previewRequest = JSON.parse(request.mock.calls.find(([url]) => url.endsWith('/preview'))[1].body);
    expect(previewRequest.password).toBeFalsy();
    act(() => container.querySelector('input[type=checkbox]').click());
    expect(button('Create account').disabled).toBe(true);
    change('#admin-password', 'temporary-test-password');
    expect(button('Create account').disabled).toBe(false);
    await act(async () => button('Create account').click());
    const executeRequest = JSON.parse(request.mock.calls.find(([url]) => url.endsWith('/execute'))[1].body);
    expect(executeRequest).toEqual({preview_id: 'preview-id', password: 'temporary-test-password'});
    expect(request.mock.calls.find(([url]) => url.endsWith('/preview'))[0]).toContain('/plugins/se.fysiksektionen.mattermost.keycloak/admin/');
    expect(request.mock.calls.find(([url]) => url.endsWith('/execute'))[0]).toContain('/plugins/se.fysiksektionen.mattermost.keycloak/admin/');
    expect(container.textContent).not.toContain('temporary-test-password');
});

it('disables the selected form when its owner returns invalid options', async () => {
    request.mockImplementationOnce(async () => ({version: 2, actions: []}));
    await act(async () => button('Re-run international onboarding').click());
    expect(container.querySelector('[role=alert]').textContent).toContain('unavailable or incompatible');
    expect(container.querySelector('fieldset').disabled).toBe(true);
    expect(request.mock.calls.some(([url]) => url.includes('/plugins/se.fysiksektionen.mattermost.keycloak/admin/capabilities'))).toBe(true);
});

it('lands on the status page with every action category collapsed', () => {
    const categories = Array.from(container.querySelectorAll('nav section'), (section) => section.getAttribute('aria-label'));
    expect(categories).toEqual(['General', 'Default channels', 'Keycloak', 'Google Groups', 'Dagblad']);
    expect(button('Status', 'nav').getAttribute('aria-pressed')).toBe('true');
    expect(Array.from(container.querySelectorAll('nav [aria-expanded]'), (entry) => entry.getAttribute('aria-expanded'))).toEqual(['false', 'false', 'false', 'false', 'false']);
    expect(container.querySelector('nav [aria-label="General"] [hidden]')).not.toBe(null);
    expect(container.querySelector('form')).toBe(null);
    expect(request.mock.calls.some(([url]) => url.includes('/options'))).toBe(false);

    act(() => container.querySelector('nav [aria-label="Keycloak"] [aria-expanded]').click());
    expect(container.querySelector('nav [aria-label="Keycloak"] [aria-expanded]').getAttribute('aria-expanded')).toBe('true');
    expect(container.querySelector('nav [aria-label="Keycloak"] [hidden]')).toBe(null);
    expect(container.querySelector('nav [aria-label="General"] [hidden]')).not.toBe(null);
});

it('shows plugin states and owner status reports on the status page', () => {
    const card = (name) => container.querySelector(`[aria-label="Plugin status"] article[aria-label="${name}"]`);
    expect(card('F Dagblad').textContent).toContain('Running · v1.2.3');
    expect(card('F Dagblad').textContent).toContain('Invalid settings');
    expect(card('F Dagblad').textContent).toContain('Set a Mistral API key.');
    expect(card('F Dagblad').querySelector('.admin-level').textContent).toBe('Error');
    expect(card('F General').textContent).toContain('does not report status');
    expect(card('F Translator').textContent).toContain('Not running');
    expect(card('F Föhseriet').textContent).toContain('Not installed');
    expect(request.mock.calls.filter(([url]) => url.endsWith('/admin/status')).map(([url]) => url).sort()).toEqual([
        '/plugins/se.fysiksektionen.mattermost.digest/admin/status',
        '/plugins/se.fysiksektionen.mattermost.general/admin/status',
    ]);
});

it('shows only actions advertised by their owning plugins and skips empty categories', async () => {
    act(() => unmount(container));
    request.mockClear();
    request.mockImplementation(async (url) => {
        if (url.includes('.default-channels/admin/capabilities')) {
            return {version: 1, actions: ['categories', 'mass_add']};
        }
        if (url.includes('.keycloak/admin/capabilities')) {
            return {version: 2, actions: ['international_onboarding']};
        }
        if (url.includes('.digest/admin/capabilities')) {
            throw Object.assign(new Error('Plugin not found'), {status_code: 404});
        }
        if (url.endsWith('/capabilities')) {
            return {version: 1, actions: []};
        }
        if (url.endsWith('/status')) {
            throw Object.assign(new Error('Not found'), {status_code: 404});
        }
        return {system_admin: true, teams: [], channels: []};
    });
    await openDashboard();
    const categories = Array.from(container.querySelectorAll('nav section'), (section) => section.getAttribute('aria-label'));
    expect(categories).toEqual(['Default channels']);
    expect(container.querySelectorAll('nav section > div button')).toHaveLength(1);
    await act(async () => button('Sync categories', 'nav').click());
    expect(button('Sync categories', 'nav').getAttribute('aria-pressed')).toBe('true');
    expect(container.querySelector('form h2').textContent).toBe('Sync categories');
    expect(request.mock.calls.filter(([url]) => url.includes('/options')).map(([url]) => url)).toEqual([
        '/plugins/se.fysiksektionen.mattermost.default-channels/admin/options?team_id=',
    ]);
});

it('shows only the status page when no actions are available', async () => {
    act(() => unmount(container));
    request.mockClear();
    request.mockRejectedValue(Object.assign(new Error('Feature disabled'), {status_code: 503}));
    await openDashboard();
    expect(container.querySelector('nav section, form')).toBe(null);
    expect(button('Status', 'nav').getAttribute('aria-pressed')).toBe('true');
    expect(container.querySelector('[aria-label="Plugin status"]')).not.toBe(null);
    expect(request.mock.calls.every(([url]) => url.endsWith('/capabilities') || url.endsWith('/status'))).toBe(true);
});

it('sends action parameters and shows returned secrets once without a password prompt', async () => {
    await act(async () => button('Ban Keycloak account').click());
    change('#admin-username', 'spammer');
    change('#admin-param-reason', 'Spam');
    preview.changes = [{kind: 'ban', username: 'spammer', before: 'Active', after: 'Banned'}];
    await generate();
    const body = JSON.parse(request.mock.calls.find(([url]) => url.endsWith('/preview'))[1].body);
    expect(body).toMatchObject({action: 'keycloak_ban', username: 'spammer', params: {reason: 'Spam'}});
    expect(request.mock.calls.find(([url]) => url.endsWith('/preview'))[0]).toContain('.keycloak/admin/preview');

    await act(async () => button('Reset Keycloak password').click());
    change('#admin-username', 'student');
    await generate();
    const reset = JSON.parse(request.mock.calls.filter(([url]) => url.endsWith('/preview')).pop()[1].body);
    expect(reset.params).toBeUndefined();
    expect(reset.name).toBeUndefined();
    expect(container.querySelector('input[type=password]')).toBe(null);
    applyResult = {completed: 1, queued: 0, failed: 0, message: 'Password reset.', secrets: [{label: 'Temporary password for @student', value: 'Secret-123'}]};
    act(() => container.querySelector('[aria-label="Change preview"] input[type=checkbox]').click());
    await act(async () => button('Reset password').click());
    expect(container.querySelector('.admin-secret').textContent).toContain('Secret-123');
    expect(container.textContent).toContain('Shown only once');
});

it('does not send fields hidden for the selected Keycloak deletion mode', async () => {
    await act(async () => button('Delete Keycloak account').click());
    change('#admin-username', 'student');
    change('#admin-param-mode', 'email');
    expect(container.querySelector('#admin-username')).toBe(null);
    change('#admin-email', 'student@example.org');
    await generate();
    const body = JSON.parse(request.mock.calls.find(([url]) => url.endsWith('/preview'))[1].body);
    expect(body).toMatchObject({action: 'keycloak_delete', username: '', email: 'student@example.org', params: {mode: 'email'}});
});

it('sends only the fields for the selected Keycloak migration mode', async () => {
    await act(async () => button('Migrate to Keycloak').click());
    change('#admin-param-mode', 'create');
    change('#admin-username', 'student');
    change('#admin-param-keycloak_email', 'student@example.org');
    await generate();

    change('#admin-param-mode', 'prep');
    expect(container.querySelector('#admin-username, #admin-param-keycloak_email')).toBe(null);
    change('#admin-param-google_email', 'student@fysiksektionen.se');
    await generate();

    change('#admin-param-mode', 'update');
    expect(container.querySelector('#admin-param-google_email, #admin-param-keycloak_email')).toBe(null);
    await generate();

    const calls = request.mock.calls.filter(([url]) => url.endsWith('.keycloak/admin/preview'));
    expect(calls.map(([, options]) => JSON.parse(options.body))).toMatchObject([
        {action: 'keycloak_migrate_keycloak', username: 'student', params: {mode: 'create', keycloak_email: 'student@example.org'}},
        {action: 'keycloak_migrate_keycloak', username: '', params: {mode: 'prep', google_email: 'student@fysiksektionen.se'}},
        {action: 'keycloak_migrate_keycloak', username: 'student', params: {mode: 'update'}},
    ]);
    expect(calls.map(([, options]) => Object.keys(JSON.parse(options.body).params).sort())).toEqual([
        ['keycloak_email', 'mode'],
        ['google_email', 'mode'],
        ['mode'],
    ]);
});

it('offers reaction entries from the owner options without a team selector', async () => {
    await act(async () => button('Backfill reaction channels').click());
    expect(container.querySelector('#admin-team')).toBe(null);
    const choices = Array.from(container.querySelectorAll('#admin-param-rule option'), (entry) => entry.value);
    expect(choices).toEqual(['', 'all', '1']);
    change('#admin-param-rule', 'all');
    await generate();
    const body = JSON.parse(request.mock.calls.find(([url]) => url.endsWith('/preview'))[1].body);
    expect(body).toMatchObject({action: 'reaction_backfill', params: {rule: 'all'}});
});

it('re-runs international onboarding for one user through the Keycloak plugin', async () => {
    preview = {
        id: 'international-preview',
        expires_at: Date.now() + 300000,
        summary: 'Re-run international onboarding for @student.',
        warnings: ['Applying re-runs every onboarding step.'],
        changes: [
            {kind: 'add_team', user_id: 'student-id', username: 'student', channel: 'Team: English', before: 'Not a team member', after: 'Team member'},
            {kind: 'add_team', user_id: 'student-id', username: 'student', channel: 'Team: Swedish', before: 'Not a team member', after: 'Team member'},
        ],
    };
    applyResult = {completed: 3, queued: 0, failed: 1, status: 'partial', message: 'International onboarding partially completed.'};
    await act(async () => button('Re-run international onboarding').click());
    expect(container.querySelector('#admin-team')).toBe(null);
    expect(container.querySelector('#admin-channel')).toBe(null);
    change('#admin-username', '@student');
    await generate();
    const previewCall = request.mock.calls.find(([url]) => url.endsWith('/preview'));
    expect(previewCall[0]).toContain('/plugins/se.fysiksektionen.mattermost.keycloak/admin/');
    expect(JSON.parse(previewCall[1].body)).toMatchObject({action: 'international_onboarding', username: '@student'});
    expect(container.querySelectorAll('tbody tr')).toHaveLength(2);
    act(() => container.querySelector('input[type=checkbox]').click());
    await act(async () => button('Apply reviewed').click());
    expect(JSON.parse(request.mock.calls.find(([url]) => url.endsWith('/execute'))[1].body)).toEqual({preview_id: 'international-preview', password: ''});
    expect(container.querySelector('[aria-label="Action result"]').textContent).toContain('Completed with errors');
    expect(container.querySelector('[aria-label="Action result"]').textContent).toContain('1 failed');
});

it('inspects an account without creating a preview and clears details on edits', async () => {
    request.mockImplementation(async (url) => {
        if (url.endsWith('/capabilities')) {
            return {version: 1, actions: ['keycloak_inspect']};
        }
        if (url.includes('/options')) {
            return {system_admin: true, teams: [], channels: []};
        }
        return {username: 'example', auth_service: 'openid', keycloak: {username: 'linked-user', email: 'example@example.org', first_name: 'Example', last_name: 'User'}};
    });
    await act(async () => button('Inspect Keycloak account').click());
    change('#admin-username', 'example');
    await generate();
    expect(request.mock.calls.find(([url]) => url.endsWith('/keycloak-account'))[1].body).toBe(JSON.stringify({username: 'example'}));
    expect(container.querySelector('[aria-label="Keycloak account details"]').textContent).toContain('example@example.org');
    expect(container.querySelector('[aria-label="Keycloak account details"]').textContent).toContain('openid');
    expect(container.querySelector('[aria-label="Keycloak account details"]').textContent).not.toContain('auth_data');
    expect(container.querySelector('[aria-label="Change preview"]')).toBe(null);
    change('#admin-username', 'another');
    expect(container.querySelector('[aria-label="Keycloak account details"]')).toBe(null);
});

it('searches posts in selected teams and channels without a preview', async () => {
    request.mockImplementation(async (url) => {
        if (url.includes('/options')) {
            return {system_admin: true, teams: [{id: 'team', name: 'Fysiksektionen'}], channels: []};
        }
        return {results: [{id: 'post', team: 'Fysiksektionen', channel: 'Secret', username: 'member', create_at: 1, message: 'Exam on Monday', permalink: 'https://chat.example/f/pl/post'}], channels: 2, limit: 100, truncated: true, timed_out: false};
    });
    await act(async () => button('Search posts').click());
    expect(container.querySelector('#admin-team')).toBe(null);
    expect(button('Search posts', 'form').disabled).toBe(true);
    change('#admin-pattern', '(?i)exam');
    act(() => container.querySelector('#admin-search-teams').click());
    act(() => container.querySelector('#admin-search-channels').click());
    await generate();
    expect(JSON.parse(request.mock.calls.find(([url]) => url.endsWith('/se.fysiksektionen.mattermost.general/admin/post-search'))[1].body)).toEqual({pattern: '(?i)exam', team_ids: ['other'], channel_ids: ['secret']});
    const results = container.querySelector('[aria-label="Search results"]');
    expect(results.textContent).toContain('1 matching post');
    expect(results.textContent).toContain('Exam on Monday');
    expect(results.textContent).toContain('older matches may exist');
    expect(results.querySelector('a').getAttribute('href')).toBe('https://chat.example/f/pl/post');
    expect(request.mock.calls.some(([url]) => url.endsWith('/preview'))).toBe(false);
});

it('sends the new URL name only to actions that use it', async () => {
    request.mockImplementation(async (url) => {
        if (url.includes('/options')) {
            return {system_admin: true, teams: [{id: 'team', name: 'Fysiksektionen', url_name: 'fysik'}], channels: [{id: 'ts', name: 'Town Square', url_name: 'town-square', built_in: true}, {id: 'news', name: 'News'}, {id: 'secret', name: 'Secret', private: true}]};
        }
        return preview;
    });
    await act(async () => button('Switch Town Square').click());
    expect(Array.from(container.querySelectorAll('#admin-channel option')).map((entry) => entry.value)).toEqual(['', 'news']);
    expect(container.textContent).toContain('Current Town Square: Town Square (URL name: town-square)');
    change('#admin-channel', 'news');
    change('#admin-name', 'old-town');
    await generate();
    expect(JSON.parse(request.mock.calls.filter(([url]) => url.endsWith('/preview')).pop()[1].body)).toMatchObject({action: 'town_square_switch', channel_id: 'news', name: 'old-town'});
    await act(async () => button('Add team members').click());
    await generate();
    expect(JSON.parse(request.mock.calls.filter(([url]) => url.endsWith('/preview')).pop()[1].body)).not.toHaveProperty('name');
});

it('previews and optionally publishes a selected test digest', async () => {
    request.mockImplementation(async (url) => {
        if (url.endsWith('/capabilities')) {
            return {version: 1, actions: ['digest_test']};
        }
        if (url.includes('/options')) {
            return {system_admin: true, teams: [], channels: []};
        }
        if (url.endsWith('/digest-preview')) {
            return {
                id: 'digest-preview',
                expires_at: Date.now() + 300000,
                channel_id: 'weekly-en',
                parts: ['## Weekly digest\n\n- **Title** — Summary'],
                excluded: [{id: 'post:excluded-id', kind: 'recent', verdict: 'irrelevant', messages: [{id: 'excluded-id', text: 'Personal announcement', new: true}]}],
            };
        }
        return {message: 'Test digest published. Scheduled coverage was not changed.'};
    });
    await act(async () => button('Test digest').click());
    change('#admin-digest-cadence', 'weekly');
    change('#admin-digest-language', 'en');
    await generate();
    const previewCall = request.mock.calls.find(([url]) => url.endsWith('/digest-preview'));
    expect(previewCall[0]).toContain('/plugins/se.fysiksektionen.mattermost.digest/admin/');
    expect(JSON.parse(previewCall[1].body)).toEqual({cadence: 'weekly', language: 'en'});
    expect(container.querySelector('[aria-label="Test digest preview"]').textContent).toContain('Summary');
    expect(container.querySelector('[aria-label="Posts not included by Mistral"]').textContent).toContain('Irrelevant · post:excluded-id');
    expect(container.querySelector('[aria-label="Posts not included by Mistral"]').textContent).toContain('Personal announcement');
    expect(button('Publish test digest')).toBeFalsy();
    change('#admin-digest-delivery', 'publish');
    expect(container.querySelector('[aria-label="Test digest preview"]')).toBe(null);
    await generate();
    expect(button('Publish test digest').disabled).toBe(true);
    act(() => container.querySelector('input[type=checkbox]').click());
    await act(async () => button('Publish test digest').click());
    const publishCall = request.mock.calls.find(([url]) => url.endsWith('/digest-publish'));
    expect(JSON.parse(publishCall[1].body)).toEqual({preview_id: 'digest-preview'});
    expect(container.querySelector('[role=status]').textContent).toContain('Scheduled coverage was not changed');
});

it('clears digest coverage only after explicit confirmation', async () => {
    request.mockImplementation(async (url) => {
        if (url.endsWith('/capabilities')) {
            return {version: 1, actions: ['digest_clear_coverage']};
        }
        if (url.includes('/options')) {
            return {system_admin: true, teams: [], channels: []};
        }
        return {message: 'Daily and weekly coverage reset for all teams.'};
    });
    await act(async () => button('Clear digest coverage').click());
    expect(container.querySelector('#admin-team')).toBe(null);
    const optionsCall = request.mock.calls.find(([url]) => url.endsWith('/options'));
    expect(optionsCall).toBeTruthy();
    expect(optionsCall[0]).not.toContain('team_id');
    const clearButton = button('Clear coverage');
    expect(clearButton.disabled).toBe(true);
    expect(container.querySelector('.admin-check').textContent).toContain('for all teams');
    act(() => container.querySelector('input[type=checkbox]').click());
    await act(async () => clearButton.click());
    const clearCall = request.mock.calls.find(([url]) => url.endsWith('/digest-clear-state'));
    expect(clearCall[0]).toContain('/plugins/se.fysiksektionen.mattermost.digest/admin/');
    expect(JSON.parse(clearCall[1].body)).toEqual({confirm: true});
    expect(container.querySelector('[role=status]').textContent).toContain('coverage reset for all teams');
});
