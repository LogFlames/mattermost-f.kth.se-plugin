const {createRequire} = require('node:module');

const webappRequire = createRequire(`${__dirname}/webapp/package.json`);
const {FlatCompat} = webappRequire('@eslint/eslintrc');
const eslintJs = webappRequire('@eslint/js');
const compat = new FlatCompat({
    baseDirectory: `${__dirname}/webapp`,
    recommendedConfig: eslintJs.configs.recommended,
});

module.exports = compat.config(webappRequire('./.eslintrc.json'));
