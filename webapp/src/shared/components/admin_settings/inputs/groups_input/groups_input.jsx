import React from 'react';
import PropTypes from 'prop-types';
import AsyncSelect from 'react-select/async';

import {wrappedSelectStyles} from '../select_styles';

export const getGroupLabel = (group) => {
    if (typeof group === 'string') {
        return `Unavailable group (${group})`;
    }
    return group.name ? `@${group.name}` : group.display_name || `Unnamed group (${group.id})`;
};

export default function GroupsInput({groups, actions, onChange, onInputChange, isMulti, placeholder, id, wrapContent}) {
    const [error, setError] = React.useState('');
    const loadOptions = async (term) => {
        try {
            const response = await actions.searchGroups({q: term, filter_archived: false, page: 0, per_page: 50});
            if (response.error || response.err) {
                throw response.error || response.err;
            }
            if (!Array.isArray(response.data)) {
                throw new Error('Group search returned an invalid response.');
            }
            setError('');
            return response.data;
        } catch {
            // Redux actions log API diagnostics; keep the visible message safe.
            setError('Could not search Mattermost groups. Check group availability and permissions.');
            return [];
        }
    };
    const unavailable = groups.some((group) => typeof group === 'string');

    return (
        <React.Fragment>
            <AsyncSelect
                isMulti={isMulti}
                defaultOptions={true}
                loadOptions={loadOptions}
                onChange={onChange}
                onInputChange={onInputChange}
                getOptionValue={(group) => group.id || group}
                getOptionLabel={getGroupLabel}
                placeholder={placeholder}
                inputId={id}
                aria-label={placeholder}
                value={groups}
                isClearable={true}
                menuPortalTarget={document.body}
                styles={{menuPortal: (provided) => ({...provided, zIndex: 9999}), ...(wrapContent ? wrappedSelectStyles : {})}}
            />
            {(error || unavailable) &&
                <div role='alert'>{error || 'Could not load a saved group. Its ID is preserved; verify that the group still exists.'}</div>}
        </React.Fragment>
    );
}

GroupsInput.propTypes = {
    groups: PropTypes.array.isRequired,
    actions: PropTypes.shape({searchGroups: PropTypes.func.isRequired}).isRequired,
    onChange: PropTypes.func.isRequired,
    onInputChange: PropTypes.func,
    isMulti: PropTypes.bool,
    placeholder: PropTypes.string,
    id: PropTypes.string,
    wrapContent: PropTypes.bool,
};
