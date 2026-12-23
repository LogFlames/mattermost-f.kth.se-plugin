// Written by GPT-5.6 Luna

import React from 'react';
import PropTypes from 'prop-types';
import {connect} from 'react-redux';
import {bindActionCreators} from 'redux';

import {getProfilesByIds} from 'mattermost-redux/actions/users';
import {getTeam, getTeams} from 'mattermost-redux/actions/teams';
import {getChannel} from 'mattermost-redux/actions/channels';
import {getGroup} from 'mattermost-redux/actions/groups';

import ChannelsInput from './inputs/channels_input';
import TeamsInput from './inputs/teams_input';
import UsersInput from './inputs/users_input';
import StringsInput from './inputs/strings_input';
import GroupsInput, {getGroupLabel} from './inputs/groups_input';
import EmojiInput from './inputs/emoji_input';

const MULTISELECT_TYPES = new Set(['channels', 'teams', 'users', 'groups']);
const SINGLESELECT_TYPES = new Set(['channel', 'team', 'user', 'group']);
const SELECT_TYPES = new Set([...MULTISELECT_TYPES, ...SINGLESELECT_TYPES]);
const FIELD_TYPES = new Set(['string', 'strings', 'emoji', 'number', 'int', 'boolean', 'bool', ...SELECT_TYPES]);

const getId = (value) => {
    if (value && typeof value === 'object') {
        return value.id;
    }

    return value;
};

const getError = (response) => response && (response.error || response.err);

const asArray = (value) => {
    if (value === null || typeof value === 'undefined') {
        return [];
    }

    return Array.isArray(value) ? value : [value];
};

const normalizeField = (field) => {
    const normalized = {
        isMulti: field.isMulti ?? MULTISELECT_TYPES.has(field.type),
        ...field,
    };

    if (!normalized.name || !FIELD_TYPES.has(normalized.type)) {
        throw new Error(`Unsupported matrix setting field: ${normalized.name || '<unnamed>'}`);
    }

    return normalized;
};

const normalizeFields = (fields) => {
    if (!Array.isArray(fields) || fields.length === 0) {
        throw new Error('createMatrixSetting requires at least one field');
    }

    const normalized = fields.map(normalizeField);
    const names = normalized.map((field) => field.name);
    if (new Set(names).size !== names.length) {
        throw new Error('Matrix setting field names must be unique');
    }

    return normalized;
};

const getDefaultValue = (field) => {
    if (typeof field.defaultValue !== 'undefined') {
        return field.defaultValue;
    }

    if (field.type === 'boolean' || field.type === 'bool') {
        return false;
    }

    if (field.type === 'strings' || field.type === 'channels' || field.type === 'users' || ((field.type === 'teams' || field.type === 'groups' || field.type === 'emoji') && field.isMulti)) {
        return [];
    }

    return field.type === 'teams' ? null : '';
};

const getRecordValue = (record, field) => {
    if (record && typeof record[field.name] !== 'undefined') {
        return record[field.name];
    }

    return getDefaultValue(field);
};

const serializeValue = (field, value) => {
    if (!SELECT_TYPES.has(field.type)) {
        return value;
    }

    if (field.isMulti) {
        return asArray(value).map(getId).filter((id) => typeof id !== 'undefined' && id !== null && id !== '');
    }

    return getId(asArray(value)[0]) || null;
};

const compareValues = (a, b) => {
    const normalize = (value) => (Array.isArray(value) ? value.join(',') : value);
    return String(normalize(a) ?? '').localeCompare(String(normalize(b) ?? ''), 'en', {numeric: true, sensitivity: 'base'});
};

// sort is true (field order), an array of field names, or a comparator.
const createSorter = (sort, fields) => {
    if (!sort) {
        return (entries) => entries;
    }

    if (typeof sort === 'function') {
        return (entries) => [...entries].sort(sort);
    }

    const names = Array.isArray(sort) ? sort : fields.map((field) => field.name);
    return (entries) => [...entries].sort((a, b) => {
        for (const name of names) {
            const result = compareValues(a[name], b[name]);
            if (result !== 0) {
                return result;
            }
        }
        return 0;
    });
};

const DEFAULT_MAX_HEIGHT = '70vh';

const getInitialRecord = (record, fields) => fields.reduce((result, field) => {
    result[field.name] = getRecordValue(record, field);
    return result;
}, {});

const entriesToRecord = (entries) => entries.reduce((result, [name, fieldValue]) => {
    result[name] = fieldValue;
    return result;
}, {});

const keepSelectedIDs = (field, ids, items) => {
    const byID = new Map(asArray(items).filter(Boolean).map((item) => [getId(item), item]));
    const values = ids.map((id) => byID.get(id) || id);
    return field.isMulti ? values : values[0];
};

const hydrateField = async (field, value, actions) => {
    if (!SELECT_TYPES.has(field.type)) {
        return value;
    }

    const ids = asArray(value).map(getId).filter(Boolean);
    if (!ids.length) {
        return field.isMulti ? [] : null;
    }

    if (field.type === 'users' || field.type === 'user') {
        const response = await actions.getProfilesByIds(ids);
        return keepSelectedIDs(field, ids, getError(response) ? [] : response?.data);
    }

    if (field.type === 'groups' || field.type === 'group') {
        const groups = await Promise.all(ids.map(async (id) => {
            const response = await actions.getGroup(id);
            if (getError(response) || !response?.data) {
                throw new Error(`Could not load saved group (${id}).`);
            }
            return response.data;
        }));
        return keepSelectedIDs(field, ids, groups);
    }

    if (field.type === 'teams' || field.type === 'team') {
        const responses = await Promise.all(ids.map((id) => actions.getTeam(id)));
        return keepSelectedIDs(field, ids, responses.filter((response) => !getError(response)).map((response) => response?.data));
    }

    if (field.type === 'channels' || field.type === 'channel') {
        const channelResponses = await Promise.all(ids.map((id) => actions.getChannel(id)));
        const channels = channelResponses.filter((response) => !getError(response) && response?.data).map((response) => response.data);
        const teamsResponse = await actions.getTeams(0, 60);
        const teams = !getError(teamsResponse) && Array.isArray(teamsResponse?.data) ? teamsResponse.data : [];

        return keepSelectedIDs(field, ids, channels.map((channel) => ({
            ...channel,
            team_display_name: teams.find((team) => team?.id === channel.team_id)?.display_name || '<Team Not Found>',
        })));
    }

    throw new Error(`hydrateField not implemented for matrix setting field type: ${field.type}`);
};

// True when current already holds full objects for exactly the incoming ids, so refetching is unnecessary
// and a failed lookup cannot drop a selection the user just made.
const isHydratedFrom = (field, current, incoming) => {
    const currentItems = asArray(current);
    if (!currentItems.every((item) => item && typeof item === 'object')) {
        return false;
    }
    const currentIds = serializeValue(field, current);
    const incomingIds = serializeValue(field, incoming);
    const normalize = (ids) => asArray(ids).join('\n');
    return normalize(currentIds) === normalize(incomingIds);
};

const MatrixEntry = ({fields, id, value, onChange, onDelete, hideDelete, actions}) => {
    const [hydratedValue, setHydratedValue] = React.useState(() => getInitialRecord(value, fields));
    const hydratedRef = React.useRef(hydratedValue);
    hydratedRef.current = hydratedValue;

    React.useEffect(() => {
        let mounted = true;
        const hydrateOrKeep = async (field) => {
            const incoming = getRecordValue(value, field);
            const current = hydratedRef.current[field.name];
            if (SELECT_TYPES.has(field.type) && isHydratedFrom(field, current, incoming)) {
                return [field.name, current];
            }
            try {
                return [field.name, await hydrateField(field, incoming, actions)];
            } catch {
                // eslint-disable-next-line no-console
                console.error('Could not load labels for saved matrix field:', field.name);
                return [field.name, incoming];
            }
        };
        Promise.all(fields.map(hydrateOrKeep)).
            then((entries) => {
                if (mounted) {
                    setHydratedValue(entriesToRecord(entries));
                }
            });

        return () => {
            mounted = false;
        };
    }, [actions, fields, value]);

    const updateField = (field, nextValue) => {
        const nextHydratedValue = {...hydratedValue, [field.name]: nextValue};
        setHydratedValue(nextHydratedValue);
        onChange(fields.reduce((record, currentField) => {
            record[currentField.name] = serializeValue(currentField, nextHydratedValue[currentField.name]);
            return record;
        }, {...value}));
    };

    const fieldRows = [[]];
    fields.forEach((field, index) => {
        fieldRows[fieldRows.length - 1].push(field);
        if (field.breakAfter && index < fields.length - 1) {
            fieldRows.push([]);
        }
    });

    return (
        <div style={styles.attributeRow}>
            {fieldRows.map((rowFields, rowIndex) => (
                <div
                    key={rowFields[0].name}
                    className='row'
                    style={{display: 'flex', flexWrap: 'nowrap', width: 'max-content', minWidth: '100%', ...(rowIndex > 0 && {marginTop: '12px'})}}
                >
                    {rowFields.map((field) => (
                        <FieldInput
                            key={field.name}
                            field={field}
                            id={`${field.name}-${id}`}
                            value={hydratedValue[field.name]}
                            onChange={(nextValue) => updateField(field, nextValue)}
                        />
                    ))}
                    {!hideDelete && rowIndex === fieldRows.length - 1 &&
                        <div style={{flexShrink: 0, padding: '0 15px'}}>
                            <button
                                type='button'
                                aria-label={`Remove row ${id}`}
                                style={styles.deleteIcon}
                                onClick={() => onDelete(id)}
                            >
                                <i className='fa fa-trash'/>
                            </button>
                        </div>}
                </div>
            ))}
        </div>
    );
};

MatrixEntry.propTypes = {
    actions: PropTypes.object.isRequired,
    fields: PropTypes.array.isRequired,
    hideDelete: PropTypes.bool,
    id: PropTypes.number,
    onChange: PropTypes.func.isRequired,
    onDelete: PropTypes.func,
    value: PropTypes.object,
};

const FieldInput = ({field, id, value, onChange}) => {
    const [inputValue, setInputValue] = React.useState('');
    const commonProps = {
        className: 'form-control',
        id,
        placeholder: field.placeholder || field.label || field.name,
    };

    if (field.type === 'strings' || field.type === 'emoji' || SELECT_TYPES.has(field.type)) {
        let input;
        if (field.type === 'emoji') {
            input = (
                <EmojiInput
                    {...commonProps}
                    value={value}
                    isMulti={field.isMulti}
                    withColons={field.withColons}
                    customOnly={field.customOnly}
                    onChange={onChange}
                    onInputChange={setInputValue}
                    wrapContent={true}
                />
            );
        } else if (field.type === 'strings') {
            input = (
                <StringsInput
                    value={asArray(value)}
                    onChange={onChange}
                    onInputChange={setInputValue}
                    wrapContent={true}
                    isValidValue={field.isValidValue}
                    placeholder={commonProps.placeholder}
                />
            );
        } else if (field.type === 'channels' || field.type === 'channel') {
            input = (
                <ChannelsInput
                    {...commonProps}
                    channels={asArray(value)}
                    isMulti={field.isMulti}
                    onChange={onChange}
                    onInputChange={setInputValue}
                    wrapContent={true}
                />
            );
        } else if (field.type === 'teams' || field.type === 'team') {
            input = (
                <TeamsInput
                    {...commonProps}
                    teams={asArray(value)}
                    isMulti={field.isMulti}
                    onChange={onChange}
                    onInputChange={setInputValue}
                    wrapContent={true}
                />
            );
        } else if (field.type === 'groups' || field.type === 'group') {
            input = (
                <GroupsInput
                    {...commonProps}
                    groups={asArray(value)}
                    isMulti={field.isMulti}
                    onChange={onChange}
                    onInputChange={setInputValue}
                    wrapContent={true}
                />
            );
        } else {
            input = (
                <UsersInput
                    {...commonProps}
                    users={asArray(value)}
                    isMulti={field.isMulti}
                    onChange={onChange}
                    onInputChange={setInputValue}
                    wrapContent={true}
                />
            );
        }
        const labels = asArray(value).map((item) => {
            if (!item) {
                return '';
            }
            if (field.type === 'groups' || field.type === 'group') {
                return getGroupLabel(item);
            }
            if (typeof item !== 'object') {
                return item;
            }
            if (field.type === 'channels' || field.type === 'channel') {
                return `${item.team_display_name || ''}/${item.display_name || ''}`;
            }
            if (field.type === 'users' || field.type === 'user') {
                return `@${item.username || ''}`;
            }
            return item.display_name || '';
        });
        return (
            <div
                className={field.className || 'col-xs-12 col-sm-3'}
                style={{flexShrink: 0, minWidth: 0, maxWidth: '400px', ...(!field.className && {width: 'max-content'})}}
            >
                <div style={styles.selectorGrid}>
                    {[commonProps.placeholder, inputValue, ...labels].map((label, index) => (
                        <span
                            key={index}
                            aria-hidden='true'
                            style={styles.selectorMeasure}
                        >
                            {label}
                        </span>
                    ))}
                    <div style={{gridArea: '1 / 1'}}>{input}</div>
                </div>
            </div>
        );
    }

    if (field.type === 'boolean' || field.type === 'bool') {
        return (
            <div className={field.className || 'col-xs-12 col-sm-2'}>
                <label>
                    <input
                        {...commonProps}
                        type='checkbox'
                        aria-label={commonProps.placeholder}
                        checked={Boolean(value)}
                        onChange={(event) => onChange(event.target.checked)}
                    />
                    {field.label || field.name}
                </label>
            </div>
        );
    }

    const type = field.type === 'number' || field.type === 'int' ? 'number' : 'text';
    return (
        <div className={field.className || 'col-xs-12 col-sm-3'}>
            <input
                {...commonProps}
                type={type}
                aria-label={commonProps.placeholder}
                value={value === null || typeof value === 'undefined' ? '' : value}
                onChange={(event) => onChange(type === 'number' && event.target.value !== '' ? Number(event.target.value) : event.target.value)}
            />
        </div>
    );
};

FieldInput.propTypes = {
    field: PropTypes.object.isRequired,
    id: PropTypes.string,
    onChange: PropTypes.func.isRequired,
    value: PropTypes.any,
};

const createConnectedEntry = (fields) => connect(
    null,
    (dispatch) => ({
        actions: bindActionCreators({getProfilesByIds, getTeam, getTeams, getChannel, getGroup}, dispatch),
    }),
)((props) => {
    return (
        <MatrixEntry
            {...props}
            fields={fields}
        />
    );
});

export default function createMatrixSetting({fields, title, sort = false, maxHeight = DEFAULT_MAX_HEIGHT}) {
    const normalizedFields = normalizeFields(fields);
    const sortEntries = createSorter(sort, normalizedFields);
    const Entry = createConnectedEntry(normalizedFields);

    class MatrixSetting extends React.Component {
        static propTypes = {
            id: PropTypes.string.isRequired,
            onChange: PropTypes.func.isRequired,
            setSaveNeeded: PropTypes.func.isRequired,
            value: PropTypes.array,
        };

        state = {
            entries: sortEntries(this.props.value || []),
            draft: {},
            showAddEntry: false,
        };

        emit = (entries) => {
            this.setState({entries});
            this.props.onChange(this.props.id, entries);
            this.props.setSaveNeeded();
        };

        renderEntry = (entry, index) => (
            <Entry
                key={index}
                id={index}
                value={entry}
                onChange={(nextEntry) => this.emit(this.state.entries.map((current, currentIndex) => (currentIndex === index ? nextEntry : current)))}
                onDelete={(deleteIndex) => this.emit(this.state.entries.filter((current, currentIndex) => currentIndex !== deleteIndex))}
            />
        );

        startAdding = () => {
            this.setState({draft: {}, showAddEntry: true});
        };

        addDraft = () => {
            this.emit(sortEntries([...this.state.entries, this.state.draft]));
            this.setState({draft: {}, showAddEntry: false});
        };

        cancelAdding = () => {
            this.setState({draft: {}, showAddEntry: false});
        };

        render() {
            return (
                <div>
                    <strong>{title}</strong>
                    {this.state.entries.length === 0 && <div style={styles.emptyState}>{'You have no entries for this setting yet.'}</div>}

                    <div style={{overflow: 'auto', maxHeight, paddingBottom: '16px'}}>
                        <div style={{minWidth: 'max-content'}}>
                            {this.state.entries.map(this.renderEntry)}
                            {this.state.showAddEntry ? <div>
                                <Entry
                                    id={this.state.entries.length}
                                    value={this.state.draft}
                                    hideDelete={true}
                                    onChange={(entry) => this.setState({draft: entry})}
                                />
                                <button
                                    className='btn btn-primary'
                                    onClick={this.addDraft}
                                >{'Add Entry'}</button>
                                <button
                                    className='btn btn-link'
                                    onClick={this.cancelAdding}
                                >{'Cancel'}</button>
                            </div> : <a onClick={this.startAdding}><strong>{'+ Add Entry'}</strong></a>}
                        </div>
                    </div>
                </div>
            );
        }
    }

    return MatrixSetting;
}

export function createValidatedMatrixSetting({validate, ...options}) {
    const MatrixSetting = createMatrixSetting(options);

    function ValidatedMatrixSetting(props) {
        const error = validate(props.value || []);
        const onChange = (id, value) => {
            props.onChange(id, value);
            if (!validate(value)) {
                props.setSaveNeeded();
            }
        };

        return (
            <React.Fragment>
                <MatrixSetting
                    {...props}
                    onChange={onChange}
                    setSaveNeeded={() => null}
                />
                {error &&
                    <div
                        className='has-error'
                        role='alert'
                        style={{color: 'red'}}
                    >
                        {error}
                    </div>}
            </React.Fragment>
        );
    }

    ValidatedMatrixSetting.propTypes = {
        onChange: PropTypes.func.isRequired,
        setSaveNeeded: PropTypes.func.isRequired,
        value: PropTypes.array,
    };

    return ValidatedMatrixSetting;
}

const styles = {
    attributeRow: {
        margin: '12px 0',
        borderBottom: '1px solid #ccc',
        padding: '4px 0 12px',
    },
    deleteIcon: {
        color: '#DB1C34',
        fontSize: '20px',
    },
    emptyState: {
        backgroundColor: 'rgba(0, 0, 0, .04)',
        borderRadius: '4px',
        margin: '8px 0',
        opacity: '0.6',
        padding: '12px',
    },
    selectorGrid: {
        display: 'grid',
        gridTemplateColumns: 'minmax(0, 1fr)',
        minWidth: '220px',
    },
    selectorMeasure: {
        gridArea: '1 / 1',
        visibility: 'hidden',
        height: 0,
        overflow: 'hidden',
        whiteSpace: 'pre',
        width: 'max-content',
        paddingRight: '72px',
    },
};

export {FIELD_TYPES, SELECT_TYPES};