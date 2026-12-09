const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/moderation/webapp/src/index.js'],
    output: {
        ...base.output,
        path: path.resolve(__dirname, '../plugins/moderation/dist/webapp/dist'),
    },
};
