const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/identity/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.identity',
        path: path.resolve(__dirname, '../plugins/identity/dist/webapp/dist'),
    },
};
