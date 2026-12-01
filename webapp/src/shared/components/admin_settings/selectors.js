import createSelectSetting from './select_setting_factory';

export const SelectChannel = createSelectSetting({
    type: 'channels',
    placeholder: 'Select channel',
});

export const SelectChannels = createSelectSetting({
    type: 'channels',
    placeholder: 'Select channels',
    isMulti: true,
});

export const SelectTeams = createSelectSetting({
    type: 'teams',
    placeholder: 'Select teams',
    isMulti: true,
});

export const SelectUsers = createSelectSetting({
    type: 'users',
    placeholder: 'Select users',
    isMulti: true,
});

export const LoggingChannel = createSelectSetting({
    type: 'channels',
    placeholder: 'Select logging channel',
});
