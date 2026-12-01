const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['./src/message-utilities_index.js'],
    output: {
        ...base.output,
        path: path.resolve(__dirname, '../plugins/message-utilities/dist/webapp/dist'),
    },
};
