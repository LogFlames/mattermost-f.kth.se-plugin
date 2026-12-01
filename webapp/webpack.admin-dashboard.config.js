const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['./src/admin-dashboard_index.js'],
    output: {
        ...base.output,
        path: path.resolve(__dirname, '../plugins/admin-dashboard/dist/webapp/dist'),
    },
};
