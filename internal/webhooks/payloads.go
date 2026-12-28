package webhooks

// ConnectionUpdate is the connection.update payload.
// QR and LastDisconnect stay in the JSON when nil: the engine struct has no omitempty.
type ConnectionUpdate struct {
	Connection     string          `json:"connection"`
	QR             *string         `json:"qr"`
	IsNewLogin     bool            `json:"isNewLogin"`
	LastDisconnect *lastDisconnect `json:"lastDisconnect"`
}

type lastDisconnect struct {
	StatusCode *int   `json:"statusCode"`
	Reason     string `json:"reason"`
	Date       string `json:"date"`
}

// InboundMessageUpsert is the inbound-message.upsert payload.
type InboundMessageUpsert struct {
	Message webhookMessage `json:"message"`
}

// OutboundMessageUpsert is the outbound-message.upsert payload.
type OutboundMessageUpsert struct {
	Message webhookMessage `json:"message"`
}

// MessagesSend is the messages.send payload.
type MessagesSend struct {
	Message webhookMessage `json:"message"`
}

// webhookMessage is a normalized message plus the ids WebhookMessage appends.
// messageId and conversationId follow the content fields.
type webhookMessage struct {
	messageReference
	IsGroup   bool              `json:"isGroup"`
	Sender    sender            `json:"sender"`
	Timestamp *string           `json:"timestamp"`
	Status    string            `json:"status,omitempty"`
	ReplyTo   *replyTo          `json:"replyTo,omitempty"`
	Mentions  []string          `json:"mentions,omitempty"`
	Ad        *messageAd        `json:"ad,omitempty"`
	Reactions []historyReaction `json:"reactions,omitempty"`
	Receipts  []receiptItem     `json:"receipts,omitempty"`
	content
	MessageID      *string `json:"messageId"`
	ConversationID *string `json:"conversationId"`
}

type messageReference struct {
	ID        *string `json:"id"`
	ChatID    *string `json:"chatId"`
	RemoteJID *string `json:"remoteJid"`
	LID       *string `json:"lid"`
	FromMe    bool    `json:"fromMe"`
}

type sender struct {
	ID   *string `json:"id"`
	Name *string `json:"name,omitempty"`
}

type replyTo struct {
	ID       string  `json:"id"`
	SenderID *string `json:"senderId,omitempty"`
	content
}

type messageAd struct {
	SourceType *string `json:"sourceType"`
	SourceID   *string `json:"sourceId"`
	SourceURL  *string `json:"sourceUrl"`
	SourceApp  *string `json:"sourceApp"`
	Title      *string `json:"title"`
	Body       *string `json:"body"`
	CtwaClid   *string `json:"ctwaClid"`
}

type content struct {
	Type          string           `json:"type"`
	Text          *string          `json:"text,omitempty"`
	Interactive   *interactive     `json:"interactive,omitempty"`
	TemplateReply *templateReply   `json:"templateReply,omitempty"`
	Selection     *selection       `json:"selection,omitempty"`
	Poll          *poll            `json:"poll,omitempty"`
	Album         *album           `json:"album,omitempty"`
	GroupInvite   *groupInvite     `json:"groupInvite,omitempty"`
	System        *systemBody      `json:"system,omitempty"`
	Unavailable   *unavailable     `json:"unavailable,omitempty"`
	Media         *messageMedia    `json:"media,omitempty"`
	Location      *messageLocation `json:"location,omitempty"`
	Contacts      []sharedContact  `json:"contacts,omitempty"`
	Reaction      *reactionContent `json:"reaction,omitempty"`
}

type historyReaction struct {
	SenderJID string  `json:"senderJid"`
	FromMe    bool    `json:"fromMe"`
	Emoji     string  `json:"emoji"`
	Timestamp *string `json:"timestamp"`
}

type interactive struct {
	Title   *string             `json:"title"`
	Footer  *string             `json:"footer"`
	Payment *payment            `json:"payment,omitempty"`
	Buttons []interactiveButton `json:"buttons"`
	List    *interactiveList    `json:"list,omitempty"`
}

type interactiveButton struct {
	Kind string  `json:"kind"`
	Text *string `json:"text"`
	ID   *string `json:"id"`
	URL  *string `json:"url"`
}

type payment struct {
	ReferenceID string        `json:"referenceId"`
	Currency    string        `json:"currency"`
	TotalAmount paymentAmount `json:"totalAmount"`
	Items       []paymentItem `json:"items"`
	PixCode     string        `json:"pixCode"`
}

type paymentAmount struct {
	Value  int64 `json:"value"`
	Offset int64 `json:"offset"`
}

type paymentItem struct {
	Name     string `json:"name"`
	Quantity int64  `json:"quantity"`
}

type interactiveList struct {
	ButtonText *string              `json:"buttonText"`
	Sections   []interactiveSection `json:"sections"`
}

type interactiveSection struct {
	Title *string          `json:"title"`
	Rows  []interactiveRow `json:"rows"`
}

type interactiveRow struct {
	ID          *string `json:"id"`
	Title       string  `json:"title"`
	Description *string `json:"description"`
}

type templateReply struct {
	SelectedID    *string `json:"selectedId"`
	SelectedIndex *int32  `json:"selectedIndex"`
}

type selection struct {
	Kind string  `json:"kind"`
	ID   *string `json:"id"`
}

type poll struct {
	Name                   string       `json:"name"`
	SelectableOptionsCount uint32       `json:"selectableOptionsCount"`
	Options                []pollOption `json:"options"`
	Votes                  []pollVote   `json:"votes"`
}

type pollOption struct {
	Name  string `json:"name"`
	Hash  string `json:"hash"`
	Votes int    `json:"votes"`
}

type pollVote struct {
	VoterID         string   `json:"voterId"`
	FromMe          bool     `json:"fromMe"`
	SelectedOptions []string `json:"selectedOptions"`
	Timestamp       *string  `json:"timestamp"`
}

type album struct {
	ExpectedImageCount uint32 `json:"expectedImageCount"`
	ExpectedVideoCount uint32 `json:"expectedVideoCount"`
}

type groupInvite struct {
	GroupJID  *string    `json:"groupJid"`
	Name      *string    `json:"name"`
	ExpiresAt *string    `json:"expiresAt"`
	URL       *string    `json:"url"`
	Thumbnail *thumbnail `json:"thumbnail"`
}

type thumbnail struct {
	MimeType string `json:"mimeType"`
	Base64   string `json:"base64"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

type systemBody struct {
	Kind     string `json:"kind"`
	Duration *int64 `json:"duration"`
	Blocked  *bool  `json:"blocked"`
}

type unavailable struct {
	Reason string `json:"reason"`
}

type messageMedia struct {
	MimeType     *string    `json:"mimeType,omitempty"`
	FileName     *string    `json:"fileName,omitempty"`
	Size         *uint64    `json:"size,omitempty"`
	Duration     *uint32    `json:"duration,omitempty"`
	Voice        *bool      `json:"voice,omitempty"`
	DownloadPath *string    `json:"downloadPath,omitempty"`
	Thumbnail    *thumbnail `json:"thumbnail,omitempty"`
}

type messageLocation struct {
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
	Name      *string  `json:"name,omitempty"`
	Address   *string  `json:"address,omitempty"`
	URL       *string  `json:"url,omitempty"`
	Ended     bool     `json:"ended,omitempty"`
}

type sharedContact struct {
	Name   *string     `json:"name"`
	VCard  *string     `json:"vcard"`
	Parsed *parsedCard `json:"parsed"`
}

type parsedCard struct {
	Name         *string      `json:"name"`
	FirstName    *string      `json:"firstName"`
	LastName     *string      `json:"lastName"`
	Phones       []vcardPhone `json:"phones"`
	Emails       []string     `json:"emails"`
	Organization *string      `json:"organization"`
}

type vcardPhone struct {
	Number string   `json:"number"`
	WAID   *string  `json:"waid"`
	Types  []string `json:"types"`
}

type reactionContent struct {
	MessageID *string `json:"messageId"`
	Emoji     string  `json:"emoji"`
}

// MessagesUpdate is the messages.update payload.
type MessagesUpdate struct {
	Messages []statusItem `json:"messages"`
}

type statusItem struct {
	messageReference
	Status    string          `json:"status,omitempty"`
	PollVotes []pollVote      `json:"pollVotes,omitempty"`
	Location  *updateLocation `json:"location,omitempty"`
}

// updateLocation is a final live location on messages.update.
// Both keys are present even when null. A message location omits missing coordinates.
type updateLocation struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

// MessageReceiptUpdate is the message-receipt.update payload.
type MessageReceiptUpdate struct {
	Receipts []receiptItem `json:"receipts"`
}

type receiptItem struct {
	messageReference
	RecipientID *string `json:"recipientId"`
	DeliveredAt *string `json:"deliveredAt"`
	ReadAt      *string `json:"readAt"`
	PlayedAt    *string `json:"playedAt"`
}

// MessagesReaction is the messages.reaction payload.
type MessagesReaction struct {
	Reactions []reactionItem `json:"reactions"`
}

type reactionItem struct {
	messageReference
	Sender    reactionSender `json:"sender"`
	Emoji     string         `json:"emoji"`
	Timestamp *string        `json:"timestamp"`
}

type reactionSender struct {
	ID     *string `json:"id"`
	FromMe bool    `json:"fromMe"`
}

// MessagesDelete is the messages.delete payload.
// The keys list and the jid/all pair are alternate shapes. omitempty drops the unset one.
type MessagesDelete struct {
	Keys []deleteKey `json:"keys,omitempty"`
	JID  string      `json:"jid,omitempty"`
	All  bool        `json:"all,omitempty"`
}

type deleteKey struct {
	RemoteJID   string `json:"remoteJid"`
	FromMe      bool   `json:"fromMe"`
	ID          string `json:"id"`
	Participant string `json:"participant,omitempty"`
}

// MessagesMediaUpdate is the messages.media-update payload.
type MessagesMediaUpdate []mediaUpdate

type mediaUpdate struct {
	Key   mediaKey    `json:"key"`
	Media *mediaPath  `json:"media"`
	Error *mediaError `json:"error"`
}

type mediaKey struct {
	RemoteJID   string `json:"remoteJid"`
	FromMe      bool   `json:"fromMe"`
	ID          string `json:"id"`
	Participant string `json:"participant,omitempty"`
}

type mediaPath struct {
	DirectPath string `json:"directPath"`
}

type mediaError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// MessagingHistorySet is the messaging-history.set payload.
type MessagingHistorySet struct {
	SyncType      string  `json:"syncType"`
	Progress      *uint32 `json:"progress"`
	ChunkOrder    *uint32 `json:"chunkOrder"`
	Conversations int     `json:"conversations"`
	Contacts      int     `json:"contacts"`
	Messages      int     `json:"messages"`
}

// ChatsUpdate is the chats.update payload.
type ChatsUpdate []chatUpdate

type chatUpdate struct {
	ID          string `json:"id"`
	Archived    *bool  `json:"archived,omitempty"`
	MuteEndTime *int64 `json:"muteEndTime,omitempty"`
	Pinned      *bool  `json:"pinned,omitempty"`
	UnreadCount *int   `json:"unreadCount,omitempty"`
}

// ChatsDelete is the chats.delete payload.
type ChatsDelete []string

// ContactsUpsert is the contacts.upsert payload.
type ContactsUpsert []contactUpsert

type contactUpsert struct {
	ID          string `json:"id"`
	LID         string `json:"lid"`
	PhoneNumber string `json:"phoneNumber"`
	Name        string `json:"name"`
}

// ContactsUpdate is the contacts.update payload.
// notify and imgUrl are alternate shapes. omitempty drops the unset one.
type ContactsUpdate []contactUpdate

type contactUpdate struct {
	ID     string  `json:"id"`
	Notify *string `json:"notify,omitempty"`
	ImgURL string  `json:"imgUrl,omitempty"`
}

// GroupsUpsert is the groups.upsert payload.
type GroupsUpsert []groupDTO

type groupDTO struct {
	ID                  string             `json:"id"`
	AddressingMode      string             `json:"addressingMode"`
	Owner               *string            `json:"owner"`
	OwnerPN             *string            `json:"ownerPn"`
	Subject             string             `json:"subject"`
	SubjectOwner        *string            `json:"subjectOwner"`
	SubjectOwnerPN      *string            `json:"subjectOwnerPn"`
	SubjectTime         *int64             `json:"subjectTime"`
	Size                int                `json:"size"`
	Creation            *int64             `json:"creation"`
	Desc                *string            `json:"desc"`
	DescID              *string            `json:"descId"`
	DescOwner           *string            `json:"descOwner"`
	DescOwnerPN         *string            `json:"descOwnerPn"`
	DescTime            *int64             `json:"descTime"`
	LinkedParent        *string            `json:"linkedParent"`
	Restrict            bool               `json:"restrict"`
	Announce            bool               `json:"announce"`
	MemberAddMode       bool               `json:"memberAddMode"`
	JoinApprovalMode    bool               `json:"joinApprovalMode"`
	IsCommunity         bool               `json:"isCommunity"`
	IsCommunityAnnounce bool               `json:"isCommunityAnnounce"`
	Participants        []groupParticipant `json:"participants"`
	EphemeralDuration   *uint32            `json:"ephemeralDuration,omitempty"`
}

type groupParticipant struct {
	ID          string  `json:"id"`
	PhoneNumber *string `json:"phoneNumber"`
	LID         *string `json:"lid"`
	Admin       *string `json:"admin"`
}

// GroupsUpdate is the groups.update payload.
type GroupsUpdate []groupUpdate

type groupUpdate struct {
	ID                string  `json:"id"`
	Author            *string `json:"author"`
	Subject           *string `json:"subject,omitempty"`
	SubjectOwner      *string `json:"subjectOwner,omitempty"`
	SubjectOwnerPN    *string `json:"subjectOwnerPn,omitempty"`
	SubjectTime       *int64  `json:"subjectTime,omitempty"`
	Desc              *string `json:"desc,omitempty"`
	DescID            *string `json:"descId,omitempty"`
	DescOwner         *string `json:"descOwner,omitempty"`
	DescOwnerPN       *string `json:"descOwnerPn,omitempty"`
	DescTime          *int64  `json:"descTime,omitempty"`
	Restrict          *bool   `json:"restrict,omitempty"`
	Announce          *bool   `json:"announce,omitempty"`
	EphemeralDuration *uint32 `json:"ephemeralDuration,omitempty"`
	JoinApprovalMode  *bool   `json:"joinApprovalMode,omitempty"`
}

// GroupParticipantsUpdate is the group-participants.update payload.
type GroupParticipantsUpdate struct {
	ID           string   `json:"id"`
	Author       *string  `json:"author"`
	Participants []string `json:"participants"`
	Action       string   `json:"action"`
}

// PresenceUpdate is the presence.update payload.
type PresenceUpdate struct {
	ID        string                   `json:"id"`
	Presences map[string]presenceEntry `json:"presences"`
}

type presenceEntry struct {
	LastKnownPresence string `json:"lastKnownPresence"`
	LastSeen          *int64 `json:"lastSeen,omitempty"`
}

// Call is the call payload.
type Call []callEvent

type callEvent struct {
	ID       string  `json:"id"`
	From     string  `json:"from"`
	ChatID   string  `json:"chatId"`
	GroupJID *string `json:"groupJid"`
	IsGroup  bool    `json:"isGroup"`
	IsVideo  bool    `json:"isVideo"`
	Status   string  `json:"status"`
	Date     string  `json:"date"`
	Offline  bool    `json:"offline"`
}

// BlocklistSet is the blocklist.set payload.
type BlocklistSet struct {
	Blocklist []string `json:"blocklist"`
}

// BlocklistUpdate is the blocklist.update payload.
type BlocklistUpdate struct {
	Blocklist []string `json:"blocklist"`
	Type      string   `json:"type"`
}

// LabelsEdit is the labels.edit payload.
type LabelsEdit struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Color        int32  `json:"color"`
	Deleted      bool   `json:"deleted"`
	PredefinedID *int32 `json:"predefinedId"`
}

// LabelsAssociation is the labels.association payload.
type LabelsAssociation struct {
	Association labelAssociation `json:"association"`
	Type        string           `json:"type"`
}

type labelAssociation struct {
	Type    string `json:"type"`
	ChatID  string `json:"chatId"`
	LabelID string `json:"labelId"`
}
