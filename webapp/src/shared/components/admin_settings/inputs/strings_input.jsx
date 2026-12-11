import React from 'react';
import PropTypes from 'prop-types';
import CreatableSelect from 'react-select/creatable';

export const isEmojiName = (value) => typeof value === 'string' && (/^:[^\s:]+:$/).test(value);

export default function StringsInput({value, onChange, placeholder, isValidValue}) {
    const values = Array.isArray(value) ? value : [];
    return (
        <CreatableSelect
            isMulti={true}
            value={values.map((item) => ({value: item, label: item}))}
            onChange={(items) => onChange((items || []).map((item) => item.value))}
            isValidNewOption={(input) => Boolean(input) && !(/\s/).test(input) && !values.includes(input) && (!isValidValue || isValidValue(input))}
            placeholder={placeholder}
            menuPortalTarget={document.body}
            styles={{menuPortal: (provided) => ({...provided, zIndex: 9999})}}
        />
    );
}

StringsInput.propTypes = {
    value: PropTypes.array,
    onChange: PropTypes.func.isRequired,
    placeholder: PropTypes.string,
    isValidValue: PropTypes.func,
};
