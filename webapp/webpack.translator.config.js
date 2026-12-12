const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/translator/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.translator',
        path: path.resolve(__dirname, '../plugins/translator/dist/webapp/dist'),
    },
};
