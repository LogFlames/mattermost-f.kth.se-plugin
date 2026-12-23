import {connect} from 'react-redux';
import {bindActionCreators} from 'redux';
import {getCustomEmojiByName, getCustomEmojis, searchCustomEmojis} from 'mattermost-redux/actions/emojis';

import EmojiInput from './emoji_input';

export default connect(null, (dispatch) => ({
    actions: bindActionCreators({getCustomEmojiByName, getCustomEmojis, searchCustomEmojis}, dispatch),
}))(EmojiInput);
