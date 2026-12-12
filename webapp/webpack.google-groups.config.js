const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/google-groups/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.google-groups',
        path: path.resolve(__dirname, '../plugins/google-groups/dist/webapp/dist'),
    },
};
