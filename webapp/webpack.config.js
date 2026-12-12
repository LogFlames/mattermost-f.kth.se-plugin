var path = require('path');

var webpack = require('webpack');

var reduxSource = path.resolve(__dirname, 'node_modules/mattermost-redux/src');

module.exports = {
    entry: ['../plugins/admin-dashboard/webapp/src/index.js'],
    resolve: {
        modules: [path.resolve(__dirname, 'src'), 'node_modules', path.resolve(__dirname, 'node_modules'), path.resolve(__dirname)],
        extensions: ['*', '.js', '.jsx', '.ts', '.tsx'],
        alias: {
            'mattermost-redux': reduxSource,
        },
    },

    // The published Redux sources use bare internal imports based on their own tsconfig.
    plugins: [
        new webpack.NormalModuleReplacementPlugin(
            /^(action_types|actions|client|constants|selectors|store|types|utils)(\/|$)/,
            (resource) => {
                if (resource.context === reduxSource || resource.context.startsWith(reduxSource + path.sep)) {
                    resource.request = path.join(reduxSource, resource.request);
                }
            },
        ),
    ],
    module: {
        rules: [
            {
                test: /\.(js|jsx|ts|tsx)?$/,
                exclude: (file) => file.includes('node_modules') && !file.startsWith(reduxSource + path.sep),
                use: {
                    loader: 'babel-loader',
                    options: {
                        cacheDirectory: true,

                        // Babel configuration is in babel.config.js because jest requires it to be there.
                    },
                },
            },
        ],
    },
    externals: {
        react: 'React',
        'react-dom': 'ReactDOM',
        redux: 'Redux',
        'react-redux': 'ReactRedux',
        'prop-types': 'PropTypes',
        'react-bootstrap': 'ReactBootstrap',
    },
    output: {
        path: path.join(__dirname, '/dist'),
        publicPath: 'auto',
        filename: 'main.js',
        chunkFilename: '[name].[contenthash].js',
        clean: true,
    },
    optimization: {
        splitChunks: {
            chunks: 'async',
            maxSize: 200 * 1024,
        },
    },
};
