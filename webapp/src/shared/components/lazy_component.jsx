import React from 'react';
import PropTypes from 'prop-types';

class LoadErrorBoundary extends React.Component {
    static propTypes = {
        children: PropTypes.node,
    };

    state = {failed: false};

    static getDerivedStateFromError() {
        return {failed: true};
    }

    componentDidCatch(error) {
        // eslint-disable-next-line no-console
        console.error('Failed to load plugin component.', error);
    }

    render() {
        if (this.state.failed) {
            return <div role='alert'>{'Could not load this plugin component. Reload the page and try again.'}</div>;
        }
        return this.props.children;
    }
}

export default function lazyComponent(load) {
    const Component = React.lazy(load);
    return function LazyComponent(props) {
        return (
            <LoadErrorBoundary>
                <React.Suspense fallback={<div>{'Loading...'}</div>}>
                    <Component {...props}/>
                </React.Suspense>
            </LoadErrorBoundary>
        );
    };
}
