var path = require('path');

module.exports = {
    entry: ['../plugins/admin-dashboard/webapp/src/index.js'],
    resolve: {
        modules: [path.resolve(__dirname, 'src'), 'node_modules', path.resolve(__dirname, 'node_modules'), path.resolve(__dirname)],
        extensions: ['*', '.js', '.jsx', '.ts', '.tsx'],
        alias: {

            // Mattermost Redux's post-list utilities are included by admin selectors; avoid bundling all timezone history.
            'moment-timezone$': require.resolve('moment-timezone/builds/moment-timezone-with-data-1970-2030'),
        },
    },
    module: {
        rules: [
            {
                test: /\.(js|jsx|ts|tsx)?$/,
                exclude: (file) => file.includes('node_modules'),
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
