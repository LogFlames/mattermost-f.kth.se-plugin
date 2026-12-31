import dashboard from '../../plugins/admin-dashboard/plugin.json';
import google from '../../plugins/google-groups/plugin.json';
import identity from '../../plugins/keycloak/plugin.json';
import messages from '../../plugins/general/plugin.json';
import moderation from '../../plugins/moderation/plugin.json';
import statistics from '../../plugins/statistics/plugin.json';
import defaultChannels from '../../plugins/default-channels/plugin.json';
import translator from '../../plugins/translator/plugin.json';

const settings = (manifest) => [
    ...(manifest.settings_schema.settings || []),
    ...(manifest.settings_schema.sections || []).flatMap((section) => section.settings || []),
];

test.each([dashboard, google, identity, messages, moderation, statistics, defaultChannels, translator])(
    '$name has no master enable setting and boolean defaults are disabled',
    (manifest) => {
        const all = settings(manifest);
        expect(all.some(({key}) => key === 'Enabled')).toBe(false);
        for (const setting of all.filter(({type}) => type === 'bool')) {
            expect(setting.default).toBe(false);
        }
    },
);

test.each([google, identity, messages, moderation, statistics, defaultChannels])('$name puts error reporting first', (manifest) => {
    expect(settings(manifest)[0]).toMatchObject({key: 'ErrorChannelID', type: 'custom'});
});

test('translator keeps its existing reporting selectors at the top', () => {
    expect(settings(translator).slice(0, 2).map(({key}) => key)).toEqual([
        'TranslatorBot_ErrorChannelID', 'TranslatorBot_AuditChannelID',
    ]);
});

test.each([dashboard, google, identity, messages, moderation, statistics, defaultChannels, translator])(
    '$name has unique setting and section keys',
    (manifest) => {
        const keys = settings(manifest).map(({key}) => key);
        const sectionKeys = (manifest.settings_schema.sections || []).map(({key}) => key);
        expect(new Set(keys).size).toBe(keys.length);
        expect(new Set(sectionKeys).size).toBe(sectionKeys.length);
    },
);

test.each([
    {manifest: google, sectionKey: 'google-workspace', expectedKeys: ['GoogleGroupsSyncServiceAccountKey', 'GoogleGroupsSyncAdminEmail', 'GoogleGroupsSyncDomain']},
    {manifest: google, sectionKey: 'group-management', expectedKeys: ['GroupManagementEnabled']},
    {manifest: google, sectionKey: 'team-channel-sync', expectedKeys: ['ChannelSyncEnabled', 'GoogleGroupsSyncMode', 'GoogleGroupsSyncOverview']},
    {manifest: google, sectionKey: 'advanced-team-removal', expectedKeys: ['GoogleGroupsTeamRemovalTime', 'GoogleGroupsTeamRemovalWarningDMText', 'GoogleGroupsTeamRemovalDMText', 'GoogleGroupsTeamRemovalStatus']},
    {manifest: google, sectionKey: 'usergroup-sync', expectedKeys: ['UsergroupSyncEnabled', 'GoogleGroupsUsergroupSyncs', 'GoogleGroupsUsergroupSyncReportOnly', 'GoogleGroupsUsergroupSyncReportChannelID']},
    {manifest: identity, sectionKey: 'keycloak', expectedKeys: ['KeycloakEnabled', 'KeycloakClientID', 'KeycloakClientSecret']},
    {manifest: identity, sectionKey: 'keycloak-account-migration', expectedKeys: ['MigrationEnabled', 'KeycloakMigrationGoogleServiceAccountKey']},
    {manifest: defaultChannels, sectionKey: 'team-join-categories', expectedKeys: ['CategoriesEnabled', 'TeamJoinCategories_OnOffBool']},
    {manifest: messages, sectionKey: 'team-membership', expectedKeys: ['TeamCommandsEnabled', 'TeamLeaveCleanupEnabled']},
    {manifest: messages, sectionKey: 'channel-membership', expectedKeys: ['MassAddEnabled']},
])('$manifest.name groups related controls in $sectionKey', ({manifest, sectionKey, expectedKeys}) => {
    const section = manifest.settings_schema.sections.find(({key}) => key === sectionKey);
    expect(section.settings.map(({key}) => key)).toEqual(expect.arrayContaining(expectedKeys));
});

test('Google Groups usergroup report channel uses a custom selector setting', () => {
    expect(settings(google).find(({key}) => key === 'GoogleGroupsUsergroupSyncReportChannelID')).toMatchObject({
        type: 'custom',
        default: '',
    });
});

test('Google Groups exposes team removal status as a custom setting', () => {
    expect(settings(google).find(({key}) => key === 'GoogleGroupsTeamRemovalStatus')).toMatchObject({type: 'custom'});
});
