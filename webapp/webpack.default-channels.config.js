const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/default-channels/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.default-channels',
        path: path.resolve(__dirname, '../plugins/default-channels/dist/webapp/dist'),
    },
};
