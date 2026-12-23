<!-- Written by GPT-5.6 Luna -->

# Matrix setting factory

`matrix_setting_factory.jsx` creates an Admin Console custom setting from a list of named fields.

```jsx
import createMatrixSetting from '../matrix_setting_factory.jsx';

const MessageSettings = createMatrixSetting({
    title: 'Messages',
    fields: [
        {name: 'messageString', type: 'string', placeholder: 'Message'},
        {name: 'emojiNames', type: 'strings', placeholder: 'Emoji names'},
        {name: 'enabled', type: 'boolean', label: 'Enabled'},
        {name: 'team', type: 'teams', isMulti: false},
        {name: 'channels', type: 'channels', isMulti: true},
        {name: 'recipients', type: 'users', isMulti: true},
        {name: 'groups', type: 'groups', isMulti: true},
    ],
});
```

Supported field types are `string`, `strings`, `emoji`, `number`, `int`, `boolean`, `bool`, `channels`, `teams`, `users`, and `groups`.
`emoji` uses the shared searchable emoji input with custom-emoji image previews.
It saves names, not IDs. By default it selects one emoji and saves its name
without colons. Search returns custom emojis; standard or not-yet-created names
can be entered manually with or without surrounding colons in either selection
mode. Set `isMulti: true` for multiple selections,
`withColons: true` to save `:name:` strings, or `customOnly: true` to restrict
selection to existing custom emojis.
The option says `Use :name:`; it adds the name to the setting and does not create
or upload an emoji in Mattermost.
Unexpected lookup failures preserve saved names and show an error.
Single-selection aliases are `channel`, `team`, `user`, and `group`.
Groups use searchable Mattermost group controls, display `@name` when available,
and persist group IDs. Search
excludes archived groups; failed saved-group lookups preserve IDs and show an
error rather than silently removing permissions. Group availability depends on
the server's group features and the administrator's permissions.
`strings` is a multi-value selector for arbitrary strings without whitespace.
Optionally supply `isValidValue(value)` on a `strings` field to impose additional
constraints on newly created values.
Select fields are hydrated for display through Mattermost Redux actions and are emitted as IDs. The generated component calls the Admin Console `onChange(settingID, entries)` callback with the configured field names instead of positional names such as `String1` or `String2`.
Selector cells grow to fit their placeholders, selected labels, and current input,
up to 400px; multiple selections wrap within the cell. Wide rows scroll horizontally.
Set `breakAfter: true` on a field to put subsequent fields on a new line within
the same entry. Fields otherwise remain on one line, and the delete control
appears on the entry's final line.

Options:

- `sort`: `true` sorts entries by field order, an array of field names sorts by those fields, and a comparator function is used as-is. Entries are sorted on load and when an entry is added, not while editing existing rows.
- `maxHeight`: maximum height of the matrix before it scrolls vertically (default `70vh`). Any CSS length can be passed per instance.

Use `createValidatedMatrixSetting` with the same options and a `validate(entries)`
function returning an error string or an empty string. It displays the error and
only marks valid changes as needing a save.

For a setting containing one selector, use `select_setting_factory.jsx`:
It supports `channels`, `teams`, `users`, and `groups`.

```jsx
import createSelectSetting from '../select_setting_factory.jsx';

const ReportChannel = createSelectSetting({
    type: 'channels',
    placeholder: 'Select report channel',
});
```