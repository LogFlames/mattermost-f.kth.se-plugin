import React from 'react';
import PropTypes from 'prop-types';
import AsyncSelect from 'react-select/async';
import AsyncCreatableSelect from 'react-select/async-creatable';
import {getEmojiImageUrl} from 'mattermost-redux/utils/emoji_utils';

import {wrappedSelectStyles} from '../select_styles';

export const isEmojiName = (value) => typeof value === 'string' && (/^:[^\s:]+:$/).test(value);

const namesFromValue = (value) => (Array.isArray(value) ? value : [value]).filter(Boolean).
    map((name) => (isEmojiName(name) ? name.slice(1, -1) : name));

export default function EmojiInput({value, actions, onChange, onInputChange, placeholder, id, wrapContent, isMulti = false, withColons = false, customOnly = false}) {
    const [selected, setSelected] = React.useState(() => namesFromValue(value).map((name) => ({name})));
    const [lookupError, setLookupError] = React.useState('');
    const [searchError, setSearchError] = React.useState('');

    React.useEffect(() => {
        let mounted = true;
        const names = namesFromValue(value);
        setSelected(names.map((name) => ({name})));
        setLookupError('');
        if (names.length) {
            const load = async () => {
                const emojis = await Promise.all(names.map(async (name) => {
                    try {
                        const response = await actions.getCustomEmojiByName(name);
                        const error = response.error || response.err;

                        // Unrestricted fields also accept system and not-yet-created emoji names.
                        if (!customOnly && error?.status_code === 404) {
                            return {name};
                        }
                        if (error || response.data?.name !== name || !response.data.id) {
                            throw new Error('Saved emoji lookup failed.');
                        }
                        return response.data;
                    } catch {
                        if (mounted) {
                            setLookupError('Could not load a saved emoji. Its name is preserved; verify that it still exists.');
                        }
                        return {name};
                    }
                }));
                if (mounted) {
                    setSelected(emojis);
                }
            };
            load();
        }
        return () => {
            mounted = false;
        };
    }, [actions, customOnly, value]);

    const loadOptions = async (term) => {
        try {
            const query = term.replace(/^:|:$/g, '');
            const response = query ?
                await actions.searchCustomEmojis(query) :
                await actions.getCustomEmojis(0, 50, 'name');
            if (response.error || response.err || !Array.isArray(response.data)) {
                throw new Error('Emoji search failed.');
            }
            setSearchError('');
            return response.data;
        } catch {
            setSearchError('Could not search custom emoji. Check emoji availability and permissions.');
            return [];
        }
    };

    const SelectComponent = customOnly ? AsyncSelect : AsyncCreatableSelect;
    return (
        <React.Fragment>
            <SelectComponent
                isMulti={isMulti}
                defaultOptions={true}
                loadOptions={loadOptions}
                value={isMulti ? selected : selected[0] || null}
                onChange={(items) => {
                    const emojis = (Array.isArray(items) ? items : [items]).filter(Boolean).map((emoji) => (
                        emoji.id ? emoji : {name: emoji.name}
                    ));
                    setSelected(emojis);
                    setLookupError('');
                    const names = emojis.map((emoji) => (withColons ? `:${emoji.name}:` : emoji.name));
                    onChange(isMulti ? names : names[0] || '');
                }}
                isValidNewOption={(input, current = [], options = []) => {
                    const name = namesFromValue(input)[0];
                    const valid = Boolean(name) && !(/[\s:]/).test(name);
                    return valid && ![...current, ...options].some((emoji) => emoji.name === name);
                }}
                allowCreateWhileLoading={true}
                formatCreateLabel={(input) => `Use ${input}`}
                getNewOptionData={(input, label) => ({name: namesFromValue(input)[0], value: input, label, __isNew__: true})}
                onInputChange={onInputChange}
                getOptionValue={(emoji) => emoji.name}
                getOptionLabel={(emoji) => emoji.label || `:${emoji.name}:`}
                formatOptionLabel={(emoji) => (
                    <span style={{display: 'flex', alignItems: 'center', gap: '8px'}}>
                        {emoji.id &&
                            <img
                                src={getEmojiImageUrl(emoji)}
                                alt=''
                                width={24}
                                height={24}
                            />}
                        {emoji.label || `:${emoji.name}:`}
                    </span>
                )}
                inputId={id}
                aria-label={placeholder}
                placeholder={placeholder}
                isClearable={true}
                menuPortalTarget={document.body}
                styles={{menuPortal: (provided) => ({...provided, zIndex: 9999}), ...(wrapContent ? wrappedSelectStyles : {})}}
            />
            {(lookupError || searchError) && <div role='alert'>{lookupError || searchError}</div>}
        </React.Fragment>
    );
}

EmojiInput.propTypes = {
    value: PropTypes.oneOfType([PropTypes.string, PropTypes.arrayOf(PropTypes.string)]),
    actions: PropTypes.shape({
        getCustomEmojiByName: PropTypes.func.isRequired,
        getCustomEmojis: PropTypes.func.isRequired,
        searchCustomEmojis: PropTypes.func.isRequired,
    }).isRequired,
    onChange: PropTypes.func.isRequired,
    onInputChange: PropTypes.func,
    placeholder: PropTypes.string,
    id: PropTypes.string,
    wrapContent: PropTypes.bool,
    isMulti: PropTypes.bool,
    withColons: PropTypes.bool,
    customOnly: PropTypes.bool,
};
