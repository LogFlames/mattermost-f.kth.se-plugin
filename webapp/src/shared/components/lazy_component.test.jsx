import React from 'react';
import ReactDOM from 'react-dom';
import {act} from 'react-dom/test-utils';

import lazyComponent from './lazy_component';

it('loads only when rendered and passes props to the loaded component', async () => {
    let resolve;
    const load = jest.fn(() => new Promise((done) => {
        resolve = done;
    }));
    const Component = lazyComponent(load);
    const container = document.createElement('div');

    expect(load).not.toHaveBeenCalled();
    act(() => {
        ReactDOM.render(<Component value='loaded'/>, container);
    });
    expect(container.textContent).toContain('Loading');
    await act(async () => {
        resolve({default: ({value}) => <div>{value}</div>});
        await new Promise((done) => setTimeout(done, 30));
    });
    expect(container.textContent).toBe('loaded');
    expect(load).toHaveBeenCalledTimes(1);
    ReactDOM.unmountComponentAtNode(container);
});

it('reports a failed chunk load instead of leaving a blank component', async () => {
    const error = new Error('chunk unavailable');
    const log = jest.spyOn(console, 'error').mockImplementation(() => null);
    const Component = lazyComponent(() => Promise.reject(error));
    const container = document.createElement('div');
    try {
        await act(async () => {
            ReactDOM.render(<Component/>, container);
            await new Promise((resolve) => setTimeout(resolve, 0));
        });
        expect(container.querySelector('[role="alert"]').textContent).toContain('Reload');
        expect(log).toHaveBeenCalledWith('Failed to load plugin component.', error);
    } finally {
        ReactDOM.unmountComponentAtNode(container);
        log.mockRestore();
    }
});
