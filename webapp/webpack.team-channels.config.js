const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/team-channels/webapp/src/index.js'],
    output: {
        ...base.output,
        path: path.resolve(__dirname, '../plugins/team-channels/dist/webapp/dist'),
    },
};
