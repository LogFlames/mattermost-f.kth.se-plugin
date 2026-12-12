const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/statistics/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.statistics',
        path: path.resolve(__dirname, '../plugins/statistics/dist/webapp/dist'),
    },
};
