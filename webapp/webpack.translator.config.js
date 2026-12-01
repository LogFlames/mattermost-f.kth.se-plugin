const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['./src/translator_index.js'],
    output: {
        ...base.output,
        path: path.resolve(__dirname, '../plugins/translator/dist/webapp/dist'),
    },
};
