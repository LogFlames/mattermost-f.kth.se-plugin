const assert = require('assert');
const {execFileSync} = require('child_process');
const fs = require('fs');
const http = require('http');
const os = require('os');
const path = require('path');

const {JSDOM, VirtualConsole} = require('jsdom');
const React = require('react');
const ReactRedux = require('react-redux');
const Redux = require('redux');

const repositoryRoot = path.resolve(__dirname, '../..');
const pluginNames = ['keycloak', 'general', 'moderation', 'digest', 'bot-settings'];
const requests = [];
const errors = [];

function extractBundles(directory) {
    const bundles = {};
    for (const name of pluginNames) {
        const pluginDir = path.join(repositoryRoot, 'plugins', name);
        const manifest = JSON.parse(fs.readFileSync(path.join(pluginDir, 'plugin.json'), 'utf8'));
        const archive = path.join(pluginDir, 'dist', `${manifest.id}-${manifest.version}.tar.gz`);
        const bundlePath = manifest.webapp.bundle_path;
        const bundleDirectory = path.posix.dirname(bundlePath);
        execFileSync('tar', ['-xzf', archive, '-C', directory, `${manifest.id}/${bundleDirectory}`]);
        const bundleDir = path.join(directory, manifest.id, bundleDirectory);
        const entry = `${manifest.id}_test_bundle.js`;
        fs.renameSync(path.join(bundleDir, path.posix.basename(bundlePath)), path.join(bundleDir, entry));
        bundles[manifest.id] = {directory: bundleDir, entry};
    }
    return bundles;
}

function createServer(bundles) {
    return http.createServer((request, response) => {
        const match = request.url.match(/^\/mattermost\/static\/plugins\/([^/]+)\/([^/?]+)$/);
        if (!match || !bundles[match[1]]) {
            errors.push(`Unexpected request: ${request.url}`);
            response.writeHead(404).end();
            return;
        }
        const [, id, filename] = match;
        requests.push({id, filename});
        const file = path.join(bundles[id].directory, filename);
        fs.readFile(file, (error, contents) => {
            if (error) {
                errors.push(`Cannot serve ${id}/${filename}: ${error.message}`);
                response.writeHead(404).end();
                return;
            }
            response.writeHead(200, {'Content-Type': 'text/javascript'});
            response.end(contents);
        });
    });
}

async function loadEntry(window, id, entry) {
    await new Promise((resolve, reject) => {
        const script = window.document.createElement('script');
        script.src = `/mattermost/static/plugins/${id}/${entry}`;
        script.onload = resolve;
        script.onerror = () => reject(new Error(`Unable to load ${id} entry bundle`));
        window.document.head.appendChild(script);
    });
}

async function waitForSelectors(window, containers) {
    const deadline = Date.now() + 10000;
    while (!containers.every((container) => container.querySelector('input') && container.textContent.includes('Select channel'))) {
        if (errors.length || window.document.querySelector('[role="alert"]') || Date.now() >= deadline) {
            throw new Error(`Plugin settings did not load: ${errors.join('; ')} ${window.document.body.textContent}`);
        }
        // eslint-disable-next-line no-await-in-loop
        await React.act(async () => {
            await new Promise((resolve) => setTimeout(resolve, 25));
        });
    }
}

async function main() {
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'mattermost-plugin-bundles-'));
    global.IS_REACT_ACT_ENVIRONMENT = true;
    let server;
    let dom;
    let ReactDOM;
    let ReactDOMClient;
    const mounted = [];
    const roots = [];
    const initialized = [];
    try {
        const bundles = extractBundles(directory);
        server = createServer(bundles);
        await new Promise((resolve, reject) => {
            server.once('error', reject);
            server.listen(0, '127.0.0.1', resolve);
        });
        const virtualConsole = new VirtualConsole();
        virtualConsole.on('jsdomError', (error) => errors.push(error.message));
        virtualConsole.on('error', (...args) => errors.push(args.join(' ')));
        dom = new JSDOM('<!doctype html><html><head></head><body></body></html>', {
            url: `http://127.0.0.1:${server.address().port}/mattermost/`,
            runScripts: 'dangerously',
            resources: 'usable',
            pretendToBeVisual: true,
            virtualConsole,
        });
        global.window = dom.window;
        global.document = dom.window.document;
        global.navigator = dom.window.navigator;

        // ReactDOM needs a window before it is imported.
        // eslint-disable-next-line global-require
        ReactDOM = require('react-dom');
        // eslint-disable-next-line global-require
        ReactDOMClient = require('react-dom/client');
        Object.assign(dom.window, {
            React,
            ReactDOM,
            ReactRedux,
            Redux,
            // eslint-disable-next-line global-require
            PropTypes: require('prop-types'),
            // eslint-disable-next-line global-require
            ReactBootstrap: require('react-bootstrap'),
        });
        const plugins = {};
        dom.window.registerPlugin = (id, plugin) => {
            plugins[id] = plugin;
        };
        await Promise.all(Object.entries(bundles).map(([id, bundle]) => loadEntry(dom.window, id, bundle.entry)));
        assert.strictEqual(requests.length, pluginNames.length, 'Entry bundles must not eagerly load chunks');
        assert.strictEqual(
            Object.keys(dom.window).filter((key) => key.startsWith('webpackChunk')).length,
            pluginNames.length,
            'Each plugin must have a distinct webpack chunk namespace',
        );

        const store = Redux.createStore((state) => state, {entities: {users: {currentUserId: ''}}});
        for (const id of Object.keys(bundles)) {
            assert(plugins[id], `${id} did not register`);
            const settings = {};
            plugins[id].initialize({
                registerAdminConsoleCustomSetting: (name, component) => {
                    settings[name] = component;
                },
                registerWebSocketEventHandler: () => null,
                registerReconnectHandler: () => null,
            }, store);
            initialized.push(plugins[id]);
            assert(settings.ErrorChannelID, `${id} did not register its channel selector`);
            const container = dom.window.document.createElement('div');
            dom.window.document.body.appendChild(container);
            mounted.push(container);
            const root = ReactDOMClient.createRoot(container);
            roots.push(root);
            React.act(() => root.render(React.createElement(ReactRedux.Provider, {store},
                React.createElement(settings.ErrorChannelID, {
                    id: 'ErrorChannelID',
                    value: null,
                    onChange: () => null,
                    setSaveNeeded: () => null,
                }))));
        }
        await waitForSelectors(dom.window, mounted);
        assert.deepStrictEqual(errors, [], 'Loading plugin chunks must not produce errors');
        for (const [id, bundle] of Object.entries(bundles)) {
            assert(requests.some((request) => request.id === id && request.filename !== bundle.entry),
                `${id} did not load a lazy chunk`);
        }
        process.stdout.write('Packaged plugin settings loaded their chunks under a subpath.\n');
    } finally {
        try {
            for (const plugin of initialized) {
                plugin.uninitialize?.();
            }
            if (ReactDOM && ReactDOMClient) {
                for (const root of roots) {
                    React.act(() => root.unmount());
                }
            }
            if (dom) {
                dom.window.close();
            }
            if (server && server.listening) {
                await new Promise((resolve, reject) => server.close((error) => (error ? reject(error) : resolve())));
            }
        } finally {
            fs.rmSync(directory, {recursive: true, force: true});
        }
    }
}

main().catch((error) => {
    // eslint-disable-next-line no-console
    console.error(error);
    process.exitCode = 1;
});
