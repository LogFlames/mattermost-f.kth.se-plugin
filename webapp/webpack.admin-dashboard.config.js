const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/admin-dashboard/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.admin-dashboard',
        path: path.resolve(__dirname, '../plugins/admin-dashboard/dist/webapp/dist'),
    },
};
