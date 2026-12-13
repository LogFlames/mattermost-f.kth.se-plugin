const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/digest/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.digest',
        path: path.resolve(__dirname, '../plugins/digest/dist/webapp/dist'),
    },
};
