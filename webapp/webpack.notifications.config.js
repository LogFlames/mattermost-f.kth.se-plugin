const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/notifications/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.notifications',
        path: path.resolve(__dirname, '../plugins/notifications/dist/webapp/dist'),
    },
};
