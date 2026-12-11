const wrapSingleLine = (provided) => ({
    ...provided,
    position: 'static',
    top: 'auto',
    transform: 'none',
    minWidth: 0,
    whiteSpace: 'normal',
    overflowWrap: 'anywhere',
});

export const wrappedSelectStyles = {
    placeholder: wrapSingleLine,
    singleValue: wrapSingleLine,
    multiValueLabel: (provided) => ({...provided, whiteSpace: 'normal', overflowWrap: 'anywhere'}),
};
