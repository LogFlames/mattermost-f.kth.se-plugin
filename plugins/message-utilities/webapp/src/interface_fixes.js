import {Client4} from 'mattermost-redux/client';

import manifest from '../../plugin.json';

const fixes = {
    profile_popover_wrap: [
        ['.user-profile-popover .user-profile-popover-content .user-profile-popover__non-heading', 'white-space', 'nowrap'],
    ],
    admin_console_layout: [
        ['.admin-console', 'overflow', 'auto'],
        ['.admin-console .admin-console__wrapper', 'height', '100%'],
    ],
};

export function createInterfaceFixes(registry, store) {
    const removed = new Map(Object.keys(fixes).map((key) => [key, new Map()]));
    const inaccessible = new WeakSet();
    let enabled = {};
    let active = true;
    let requestID = 0;
    let userID = store.getState().entities.users.currentUserId;

    function restore(key) {
        for (const [style, {property, value, priority}] of removed.get(key)) {
            if (style.getPropertyValue(property)) {
                // eslint-disable-next-line no-console
                console.warn(`Interface fix did not restore ${property}: the declaration was changed elsewhere.`);
            } else {
                style.setProperty(property, value, priority);
            }
        }
        removed.get(key).clear();
    }

    function applyRules(rules) {
        for (const rule of rules) {
            if (rule.selectorText && rule.style) {
                const selector = rule.selectorText.replace(/\s+/g, ' ').trim();
                for (const [key, targets] of Object.entries(fixes)) {
                    if (!enabled[key]) {
                        continue;
                    }
                    for (const [target, property, expected] of targets) {
                        if (selector === target && rule.style.getPropertyValue(property).trim() === expected) {
                            removed.get(key).set(rule.style, {
                                property,
                                value: rule.style.getPropertyValue(property),
                                priority: rule.style.getPropertyPriority(property),
                            });
                            rule.style.removeProperty(property);
                        }
                    }
                }
            }
            if (rule.cssRules) {
                applyRules(rule.cssRules);
            }
        }
    }

    function apply() {
        if (!active || !Object.values(enabled).some(Boolean)) {
            return;
        }
        for (const sheet of document.styleSheets) {
            try {
                applyRules(sheet.cssRules);
            } catch (error) {
                if (error.name !== 'SecurityError') {
                    throw error;
                }
                if (!inaccessible.has(sheet)) {
                    inaccessible.add(sheet);
                    // eslint-disable-next-line no-console
                    console.warn('Interface fixes cannot inspect a stylesheet due to browser security restrictions.', sheet.href);
                }
            }
        }
    }

    function setEnabled(settings) {
        for (const key of Object.keys(fixes)) {
            if (enabled[key] && !settings[key]) {
                restore(key);
            }
        }
        enabled = settings;
        apply();
    }

    async function refresh() {
        const request = ++requestID;
        if (!userID) {
            setEnabled({});
            return;
        }
        try {
            Client4.setUrl((store.getState().entities.general?.config?.SiteURL || '').replace(/\/$/, ''));
            const settings = await Client4.doFetch(`${Client4.getUrl()}/plugins/${manifest.id}/interface-fixes`, {method: 'get'});
            if (typeof settings.profile_popover_wrap !== 'boolean' || typeof settings.admin_console_layout !== 'boolean') {
                throw new Error('Invalid interface fix settings response');
            }
            if (active && request === requestID) {
                setEnabled(settings);
            }
        } catch (error) {
            if (active && request === requestID) {
                setEnabled({});
                // eslint-disable-next-line no-console
                console.error('Could not load interface fix settings.', error);
            }
        }
    }

    const observer = new MutationObserver(apply);
    observer.observe(document.head, {childList: true, subtree: true});
    document.addEventListener('load', apply, true);
    registry.registerWebSocketEventHandler(`custom_${manifest.id}_interface_fixes_changed`, refresh);
    registry.registerReconnectHandler(refresh);
    const unsubscribe = store.subscribe(() => {
        const currentUserID = store.getState().entities.users.currentUserId;
        if (currentUserID !== userID) {
            userID = currentUserID;
            refresh();
        }
    });
    refresh();

    return () => {
        active = false;
        requestID++;
        unsubscribe();
        observer.disconnect();
        document.removeEventListener('load', apply, true);
        for (const key of Object.keys(fixes)) {
            restore(key);
        }
    };
}
