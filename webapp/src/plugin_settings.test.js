import dashboard from '../../plugins/admin-dashboard/plugin.json';
import google from '../../plugins/google-groups/plugin.json';
import identity from '../../plugins/identity/plugin.json';
import messages from '../../plugins/message-utilities/plugin.json';
import statistics from '../../plugins/statistics/plugin.json';
import teams from '../../plugins/team-channels/plugin.json';
import translator from '../../plugins/translator/plugin.json';

const settings = (manifest) => [
    ...(manifest.settings_schema.settings || []),
    ...(manifest.settings_schema.sections || []).flatMap((section) => section.settings || []),
];

test.each([dashboard, google, identity, messages, statistics, teams, translator])(
    '$name has an explicitly disabled master and boolean defaults',
    (manifest) => {
        const all = settings(manifest);
        expect(all.find(({key}) => key === 'Enabled')).toMatchObject({type: 'bool', default: false});
        for (const setting of all.filter(({type}) => type === 'bool')) {
            expect(setting.default).toBe(false);
        }
    },
);

test.each([google, identity, messages, statistics, teams])('$name puts error reporting first', (manifest) => {
    expect(settings(manifest)[0]).toMatchObject({key: 'ErrorChannelID', type: 'custom'});
});

test('translator keeps its existing reporting selectors at the top', () => {
    expect(settings(translator).slice(0, 2).map(({key}) => key)).toEqual([
        'TranslatorBot_ErrorChannelID', 'TranslatorBot_AuditChannelID',
    ]);
});
