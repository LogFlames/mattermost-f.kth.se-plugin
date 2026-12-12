const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/message-utilities/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.message-utilities',
        path: path.resolve(__dirname, '../plugins/message-utilities/dist/webapp/dist'),
    },
};
