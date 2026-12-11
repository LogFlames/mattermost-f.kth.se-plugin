import React from 'react';
import PropTypes from 'prop-types';
import CreatableSelect from 'react-select/creatable';

import {wrappedSelectStyles} from './select_styles';

export const isEmojiName = (value) => typeof value === 'string' && (/^:[^\s:]+:$/).test(value);

export default function StringsInput({value, onChange, onInputChange, placeholder, isValidValue, wrapContent}) {
    const values = Array.isArray(value) ? value : [];
    return (
        <CreatableSelect
            isMulti={true}
            value={values.map((item) => ({value: item, label: item}))}
            onChange={(items) => onChange((items || []).map((item) => item.value))}
            onInputChange={onInputChange}
            isValidNewOption={(input) => Boolean(input) && !(/\s/).test(input) && !values.includes(input) && (!isValidValue || isValidValue(input))}
            placeholder={placeholder}
            menuPortalTarget={document.body}
            styles={{menuPortal: (provided) => ({...provided, zIndex: 9999}), ...(wrapContent && wrappedSelectStyles)}}
        />
    );
}

StringsInput.propTypes = {
    value: PropTypes.array,
    onChange: PropTypes.func.isRequired,
    onInputChange: PropTypes.func,
    placeholder: PropTypes.string,
    isValidValue: PropTypes.func,
    wrapContent: PropTypes.bool,
};
