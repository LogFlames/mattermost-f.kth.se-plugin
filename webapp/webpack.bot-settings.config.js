const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/bot-settings/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.bot-settings',
        path: path.resolve(__dirname, '../plugins/bot-settings/dist/webapp/dist'),
    },
};
