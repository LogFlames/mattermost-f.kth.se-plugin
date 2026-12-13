// Copyright (c) 2015-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

const config = {
    presets: [
        ['@babel/preset-env', {
            targets: {
                chrome: 110,
                firefox: 102,
                edge: 110,
                safari: '16.4',
            },
            modules: false,
            corejs: 3,
            debug: false,
            useBuiltIns: 'usage',
            shippedProposals: true,
        }],
        ['@babel/preset-react', {
            useBuiltIns: true,
        }],
        ['@babel/preset-typescript', {
            allExtensions: true,
            isTSX: true,
        }],
        ['@emotion/babel-preset-css-prop'],
    ],
    plugins: ['babel-plugin-typescript-to-proptypes'],
};

// Jest needs module transformation
config.env = {
    test: {
        presets: [
            [config.presets[0][0], {...config.presets[0][1], modules: 'auto'}],
            ...config.presets.slice(1),
        ],
        plugins: config.plugins,
    },
};

module.exports = config;
