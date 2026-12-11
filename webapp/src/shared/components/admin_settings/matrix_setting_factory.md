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
    ],
});
```

Supported field types are `string`, `strings`, `number`, `int`, `boolean`, `bool`, `channels`, `teams`, and `users`.
`strings` is a multi-value selector for arbitrary strings without whitespace.
Optionally supply `isValidValue(value)` on a `strings` field to impose additional
constraints on newly created values.
Select fields are hydrated for display through Mattermost Redux actions and are emitted as IDs. The generated component calls the Admin Console `onChange(settingID, entries)` callback with the configured field names instead of positional names such as `String1` or `String2`.
Selector cells grow to fit their placeholders, selected labels, and current input,
up to 400px; multiple selections wrap within the cell. Wide rows scroll horizontally.

Options:

- `sort`: `true` sorts entries by field order, an array of field names sorts by those fields, and a comparator function is used as-is. Entries are sorted on load and when an entry is added, not while editing existing rows.
- `maxHeight`: maximum height of the matrix before it scrolls vertically (default `70vh`). Any CSS length can be passed per instance.

Use `createValidatedMatrixSetting` with the same options and a `validate(entries)`
function returning an error string or an empty string. It displays the error and
only marks valid changes as needing a save.

For a setting containing one selector, use `select_setting_factory.jsx`:

```jsx
import createSelectSetting from '../select_setting_factory.jsx';

const ReportChannel = createSelectSetting({
    type: 'channels',
    placeholder: 'Select report channel',
});
```