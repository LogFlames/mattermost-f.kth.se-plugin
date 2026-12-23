import React from 'react';
import PropTypes from 'prop-types';

import debounce from 'lodash/debounce';
import AsyncSelect from 'react-select/async';

import {wrappedSelectStyles} from '../select_styles';

// UsersInput searches and selects user profiles displayed by username.
// Users prop can handle the user profile object or strings directly if the user object is not available.
// Returns the selected users ids in the `OnChange` value parameter.
export default class UsersInput extends React.Component {
    static propTypes = {
        placeholder: PropTypes.string,
        id: PropTypes.string,
        'aria-label': PropTypes.string,
        users: PropTypes.array,
        onChange: PropTypes.func,
        onInputChange: PropTypes.func,
        wrapContent: PropTypes.bool,
        isMulti: PropTypes.bool,
        isClearable: PropTypes.bool,
        actions: PropTypes.shape({
            searchProfiles: PropTypes.func.isRequired,
        }).isRequired,
    };

    onChange = (value) => {
        if (this.props.onChange) {
            this.props.onChange(value);
        }
    };

    getOptionValue = (user) => {
        if (user.id) {
            return user.id;
        }

        return user;
    };

    formatOptionLabel = (option) => {
        if (option.username) {
            return (
                <React.Fragment>
                    { `@${option.username}`}
                </React.Fragment>
            );
        }

        return (<React.Fragment>{'<Invalid option>'}</React.Fragment>);
    };

    debouncedSearchProfiles = debounce((term, callback) => {
        this.props.actions.searchProfiles(term).then(({data}) => {
            callback(data);
        }).catch(() => {
            // eslint-disable-next-line no-console
            console.error('Error searching user profiles in custom attribute settings dropdown.');
            callback([]);
        });
    }, 150);

    usersLoader = (term, callback) => {
        try {
            this.debouncedSearchProfiles(term, callback);
        } catch (error) {
            // eslint-disable-next-line no-console
            console.error(error);
            callback([]);
        }
    };

    render() {
        return (
            <AsyncSelect
                isMulti={this.props.isMulti}
                cacheOptions={true}
                defaultOptions={false}
                loadOptions={this.usersLoader}
                onChange={this.onChange}
                onInputChange={this.props.onInputChange}
                getOptionValue={this.getOptionValue}
                formatOptionLabel={this.formatOptionLabel}
                defaultMenuIsOpen={false}
                openMenuOnClick={false}
                isClearable={this.props.isClearable || false}
                placeholder={this.props.placeholder}
                inputId={this.props.id}
                aria-label={this.props['aria-label'] || this.props.placeholder}
                value={this.props.users}
                components={{DropdownIndicator: () => null, IndicatorSeparator: () => null}}
                menuPortalTarget={document.body}
                styles={this.props.wrapContent ? wrappedStyles : customStyles}
            />
        );
    }
}

const customStyles = {
    control: (provided) => ({
        ...provided,
        minHeight: 34,
    }),
    menuPortal: (provided) => ({
        ...provided,
        zIndex: 9999,
    }),
};

const wrappedStyles = {...customStyles, ...wrappedSelectStyles};
