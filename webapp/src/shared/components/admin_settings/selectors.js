import lazyComponent from '../lazy_component';

const createSelectSetting = (options) => lazyComponent(
    () => import('./select_setting_factory').then(({default: create}) => ({default: create(options)})),
);

export const SelectChannel = createSelectSetting({
    type: 'channels',
    placeholder: 'Select channel',
});

export const SelectChannels = createSelectSetting({
    type: 'channels',
    placeholder: 'Select channels',
    isMulti: true,
});

export const SelectPublicChannels = createSelectSetting({
    type: 'channels',
    placeholder: 'Select public channels',
    isMulti: true,
    publicOnly: true,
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

export const SelectUser = createSelectSetting({
    type: 'users',
    placeholder: 'Select user',
    isClearable: true,
});

export const SelectGroup = createSelectSetting({
    type: 'groups',
    placeholder: 'Select group',
});

export const SelectGroups = createSelectSetting({
    type: 'groups',
    placeholder: 'Select groups',
    isMulti: true,
});
