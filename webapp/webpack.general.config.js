const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/general/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.general',
        path: path.resolve(__dirname, '../plugins/general/dist/webapp/dist'),
    },
};
