import {createValidatedMatrixSetting} from '../../../../../webapp/src/shared/components/admin_settings/matrix_setting_factory';

export const validate = (entries) => {
    if (!Array.isArray(entries)) {
        return 'Configuration type error.';
    }
    const seen = new Set();
    for (const [index, entry] of entries.entries()) {
        const alias = entry && typeof entry.alias === 'string' ? entry.alias.trim().toLowerCase() : '';
        const group = entry && typeof entry.group === 'string' ? entry.group.trim() : '';
        if (!alias || !group || (/[\s<>]/).test(alias + group)) {
            return `Entry ${index + 1} requires an alias and a group.`;
        }
        if (seen.has(alias)) {
            return `Entry ${index + 1} duplicates an alias.`;
        }
        seen.add(alias);
    }
    return '';
};

export default createValidatedMatrixSetting({
    title: 'Google group aliases',
    fields: [
        {name: 'alias', type: 'string', placeholder: 'Alias (e.g. fn)'},
        {name: 'group', type: 'string', placeholder: 'Group (e.g. generalsekreterare)'},
    ],
    sort: true,
    validate,
});
