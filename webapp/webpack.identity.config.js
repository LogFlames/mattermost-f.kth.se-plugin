const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['./src/identity_index.js'],
    output: {
        ...base.output,
        path: path.resolve(__dirname, '../plugins/identity/dist/webapp/dist'),
    },
};
