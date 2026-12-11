const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/fohseriet/webapp/src/index.js'],
    output: {
        ...base.output,
        path: path.resolve(__dirname, '../plugins/fohseriet/dist/webapp/dist'),
    },
};
