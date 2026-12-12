const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/team-channels/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.team-channels',
        path: path.resolve(__dirname, '../plugins/team-channels/dist/webapp/dist'),
    },
};
