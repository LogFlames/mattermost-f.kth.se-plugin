import {Client4} from 'mattermost-redux/client';

import manifest from '../../plugin.json';

import {createInterfaceFixes} from './interface_fixes';

const profile = '.user-profile-popover .user-profile-popover-content .user-profile-popover__non-heading';
const wrapper = '.admin-console .admin-console__wrapper';

function addStyles() {
    const element = document.createElement('style');
    element.textContent = `
        ${profile} { white-space: nowrap !important; color: red; }
        .admin-console__wrapper { overflow: auto; }
        .admin-console { overflow: auto; height: 100%; }
        .admin-console > div { height: 100%; }
        ${wrapper} { position: relative; height: 100%; padding: 20px; }
        .other { white-space: nowrap; overflow: auto; height: 100%; }
    `;
    document.head.appendChild(element);
    return element;
}

function rule(element, selector) {
    return [...element.sheet.cssRules].find((item) => item.selectorText === selector).style;
}

function setup(settings) {
    const callbacks = {};
    const registry = {
        registerWebSocketEventHandler: jest.fn((name, callback) => {
            callbacks[name] = callback;
        }),
        registerReconnectHandler: jest.fn((callback) => {
            callbacks.reconnect = callback;
        }),
    };
    let userID = 'user';
    let onStoreChange;
    const unsubscribe = jest.fn();
    const store = {
        getState: () => ({entities: {
            users: {currentUserId: userID},
            general: {config: {SiteURL: 'https://example.test/mattermost/'}},
        }}),
        subscribe: (callback) => {
            onStoreChange = callback;
            return unsubscribe;
        },
    };
    const fetch = jest.spyOn(Client4, 'doFetch').mockResolvedValue(settings);
    const cleanup = createInterfaceFixes(registry, store);
    return {
        callbacks,
        fetch,
        cleanup,
        unsubscribe,
        changeUser: (id) => {
            userID = id;
            onStoreChange();
        },
    };
}

afterEach(() => {
    jest.restoreAllMocks();
});

test('switches each fix independently, applies to later stylesheets, and restores declarations on cleanup', async () => {
    const styles = addStyles();
    const controller = setup({profile_popover_wrap: true, admin_console_layout: false});
    let later;
    try {
        await Promise.resolve();
        expect(controller.fetch).toHaveBeenCalledWith(
            `https://example.test/mattermost/plugins/${manifest.id}/interface-fixes`,
            {method: 'get'},
        );
        expect(rule(styles, profile).getPropertyValue('white-space')).toBe('');
        expect(rule(styles, '.admin-console').getPropertyValue('overflow')).toBe('auto');
        expect(rule(styles, wrapper).getPropertyValue('height')).toBe('100%');

        later = addStyles();
        await Promise.resolve();
        expect(rule(later, profile).getPropertyValue('white-space')).toBe('');

        controller.fetch.mockResolvedValue({profile_popover_wrap: false, admin_console_layout: true});
        await controller.callbacks[`custom_${manifest.id}_interface_fixes_changed`]();
        expect(rule(styles, profile).getPropertyValue('white-space')).toBe('nowrap');
        expect(rule(styles, profile).getPropertyPriority('white-space')).toBe('important');
        expect(rule(styles, '.admin-console').getPropertyValue('overflow')).toBe('');
        expect(rule(styles, wrapper).getPropertyValue('height')).toBe('');
        expect(rule(styles, '.admin-console__wrapper').getPropertyValue('overflow')).toBe('auto');
        expect(rule(styles, '.admin-console > div').getPropertyValue('height')).toBe('100%');
        expect(rule(styles, '.other').getPropertyValue('overflow')).toBe('auto');
        expect(rule(later, wrapper).getPropertyValue('height')).toBe('');

        controller.cleanup();
        expect(rule(styles, '.admin-console').getPropertyValue('overflow')).toBe('auto');
        expect(rule(styles, wrapper).getPropertyValue('height')).toBe('100%');
        expect(rule(later, wrapper).getPropertyValue('height')).toBe('100%');
        expect(controller.unsubscribe).toHaveBeenCalled();
    } finally {
        controller.cleanup();
        styles.remove();
        later?.remove();
    }
});

test('ignores stale requests and restores fixes after sign-out', async () => {
    const styles = addStyles();
    let resolveOld;
    const controller = setup({profile_popover_wrap: true, admin_console_layout: true});
    try {
        await Promise.resolve();
        controller.fetch.mockImplementationOnce(() => new Promise((resolve) => {
            resolveOld = resolve;
        }));
        const old = controller.callbacks.reconnect();
        controller.changeUser('');
        expect(rule(styles, profile).getPropertyValue('white-space')).toBe('nowrap');
        expect(rule(styles, wrapper).getPropertyValue('height')).toBe('100%');
        resolveOld({profile_popover_wrap: true, admin_console_layout: true});
        await old;
        expect(rule(styles, profile).getPropertyValue('white-space')).toBe('nowrap');
    } finally {
        controller.cleanup();
        styles.remove();
    }
});

test('logs failed configuration requests and restores applied fixes', async () => {
    const styles = addStyles();
    const controller = setup({profile_popover_wrap: true, admin_console_layout: true});
    const log = jest.spyOn(console, 'error').mockImplementation(jest.fn());
    try {
        await Promise.resolve();
        controller.fetch.mockRejectedValue(new Error('offline'));
        await controller.callbacks.reconnect();
        expect(log).toHaveBeenCalled();
        expect(rule(styles, profile).getPropertyValue('white-space')).toBe('nowrap');
        expect(rule(styles, wrapper).getPropertyValue('height')).toBe('100%');
    } finally {
        controller.cleanup();
        styles.remove();
    }
});
