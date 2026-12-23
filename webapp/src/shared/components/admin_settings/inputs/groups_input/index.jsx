import {connect} from 'react-redux';
import {bindActionCreators} from 'redux';
import {searchGroups} from 'mattermost-redux/actions/groups';

import GroupsInput, {getGroupLabel} from './groups_input';

export {getGroupLabel};

export default connect(null, (dispatch) => ({
    actions: bindActionCreators({searchGroups}, dispatch),
}))(GroupsInput);
