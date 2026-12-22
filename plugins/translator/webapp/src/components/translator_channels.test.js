import {validateTranslatorChannels} from './translator_channels';

test('translator channel validation matches server name and channel-overlap rules', () => {
    expect(validateTranslatorChannels([
        {name: 'First', channel_ids: ['one', 'two'], delivery: 'reply'},
        {name: 'Second', channel_ids: ['one'], delivery: 'reply'},
    ])).toContain('duplicates a channel');
    expect(validateTranslatorChannels([
        {name: '  ', channel_ids: ['one'], delivery: 'reply'},
    ])).toContain('identifying name');
    expect(validateTranslatorChannels([
        {name: 'First', channel_ids: [' '], delivery: 'reply'},
    ])).toContain('empty channel');
});
