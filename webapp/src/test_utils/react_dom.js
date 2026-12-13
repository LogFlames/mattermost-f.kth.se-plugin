import React from 'react';
import {createRoot} from 'react-dom/client';

global.IS_REACT_ACT_ENVIRONMENT = true;

const roots = new WeakMap();

export function render(element, container) {
    let root = roots.get(container);
    if (!root) {
        root = createRoot(container);
        roots.set(container, root);
    }
    React.act(() => root.render(element));
}

export function unmount(container) {
    const root = roots.get(container);
    if (root) {
        React.act(() => root.unmount());
        roots.delete(container);
    }
}
