package db

// ListedChat is the condition for a conversation c that the web app shows: a private chat, or a group
// while the session does not ignore groups. is_group is also true for a broadcast list and a channel,
// which are stored and not shown.
const ListedChat = `(c.is_group = false OR (c.jid LIKE '%@g.us' AND NOT EXISTS (
	SELECT 1 FROM wa_configs listed_cfg WHERE listed_cfg.session_id = c.session_id AND listed_cfg.ignore_groups)))`
