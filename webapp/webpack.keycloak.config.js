const path = require('path');

const base = require('./webpack.config');

module.exports = {
    ...base,
    entry: ['../plugins/keycloak/webapp/src/index.js'],
    output: {
        ...base.output,
        uniqueName: 'se.fysiksektionen.mattermost.keycloak',
        path: path.resolve(__dirname, '../plugins/keycloak/dist/webapp/dist'),
    },
};
