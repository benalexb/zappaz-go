package normalize

// MessageReference is the public identity of a message. Nullable strings are
// always present in JSON, including null.
type MessageReference struct {
	ID        *string `json:"id"`
	ChatID    *string `json:"chatId"`
	RemoteJID *string `json:"remoteJid"`
	LID       *string `json:"lid"`
	FromMe    bool    `json:"fromMe"`
}

// Sender is who sent the message. Name is omitted when WhatsApp sent none.
type Sender struct {
	ID   *string `json:"id"`
	Name *string `json:"name,omitempty"`
}

// Content is the message body. Optional objects are omitted when absent.
// Text is an English placeholder when Type, System or Unavailable already says
// everything. Other defaults are left to the reader: a made-up value would look
// like one the sender wrote.
type Content struct {
	Type          string           `json:"type"`
	Text          *string          `json:"text,omitempty"`
	Interactive   *Interactive     `json:"interactive,omitempty"`
	TemplateReply *TemplateReply   `json:"templateReply,omitempty"`
	Selection     *Selection       `json:"selection,omitempty"`
	Poll          *Poll            `json:"poll,omitempty"`
	Album         *Album           `json:"album,omitempty"`
	GroupInvite   *GroupInvite     `json:"groupInvite,omitempty"`
	System        *System          `json:"system,omitempty"`
	Unavailable   *Unavailable     `json:"unavailable,omitempty"`
	Media         *Media           `json:"media,omitempty"`
	Location      *Location        `json:"location,omitempty"`
	Contacts      []SharedContact  `json:"contacts,omitempty"`
	Reaction      *ReactionContent `json:"reaction,omitempty"`
}

// NormalizedMessage is the public message used by webhooks and stored content.
type NormalizedMessage struct {
	MessageReference
	IsGroup   bool       `json:"isGroup"`
	Sender    Sender     `json:"sender"`
	Timestamp *string    `json:"timestamp"`
	Status    string     `json:"status,omitempty"`
	ReplyTo   *ReplyTo   `json:"replyTo,omitempty"`
	Mentions  []string   `json:"mentions,omitempty"`
	Ad        *Ad        `json:"ad,omitempty"`
	Reactions []Reaction `json:"reactions,omitempty"`
	Receipts  []Receipt  `json:"receipts,omitempty"`
	Content
}

// ReplyTo is a quote. It has no nested reply and no download path.
type ReplyTo struct {
	ID       string  `json:"id"`
	SenderID *string `json:"senderId,omitempty"`
	Content
}

// Ad is the click-to-WhatsApp ad that the customer tapped before writing.
// Its strings come with the message, so nobody has checked them.
type Ad struct {
	SourceType *string `json:"sourceType"`
	SourceID   *string `json:"sourceId"`
	SourceURL  *string `json:"sourceUrl"`
	SourceApp  *string `json:"sourceApp"`
	Title      *string `json:"title"`
	Body       *string `json:"body"`
	CtwaClid   *string `json:"ctwaClid"`
}

// TemplateReply is a template button selection.
type TemplateReply struct {
	SelectedID    *string `json:"selectedId"`
	SelectedIndex *int32  `json:"selectedIndex"`
}

// Selection is a buttons or list reply.
type Selection struct {
	Kind string  `json:"kind"`
	ID   *string `json:"id"`
}

// Poll is a poll creation plus the current votes.
type Poll struct {
	Name                   string       `json:"name"`
	SelectableOptionsCount uint32       `json:"selectableOptionsCount"`
	Options                []PollOption `json:"options"`
	Votes                  []PollVote   `json:"votes"`
}

// PollOption is one choice. Hash is the standard base64 of SHA-256(name).
type PollOption struct {
	Name  string `json:"name"`
	Hash  string `json:"hash"`
	Votes int    `json:"votes"`
}

// PollVote is one voter's current selection. An empty selection removes the vote.
type PollVote struct {
	VoterID         string   `json:"voterId"`
	FromMe          bool     `json:"fromMe"`
	SelectedOptions []string `json:"selectedOptions"`
	Timestamp       *string  `json:"timestamp"`
}

// Album counts the media the phone said it would send.
type Album struct {
	ExpectedImageCount uint32 `json:"expectedImageCount"`
	ExpectedVideoCount uint32 `json:"expectedVideoCount"`
}

// GroupInvite is a group invite card. Name is null when WhatsApp sent none.
// Thumbnail stays null until a later pass.
type GroupInvite struct {
	GroupJID  *string    `json:"groupJid"`
	Name      *string    `json:"name"`
	ExpiresAt *string    `json:"expiresAt"`
	URL       *string    `json:"url"`
	Thumbnail *Thumbnail `json:"thumbnail"`
}

// System is a disappearing-mode or block-contact stub.
type System struct {
	Kind     string `json:"kind"`
	Duration *int64 `json:"duration"`
	Blocked  *bool  `json:"blocked"`
}

// Unavailable explains a message this device cannot show.
type Unavailable struct {
	Reason string `json:"reason"`
}

// Media is a downloadable attachment. Absent fields are omitted.
type Media struct {
	MimeType     *string    `json:"mimeType,omitempty"`
	FileName     *string    `json:"fileName,omitempty"`
	Size         *uint64    `json:"size,omitempty"`
	Duration     *uint32    `json:"duration,omitempty"`
	Voice        *bool      `json:"voice,omitempty"`
	DownloadPath *string    `json:"downloadPath,omitempty"`
	Thumbnail    *Thumbnail `json:"thumbnail,omitempty"`
}

// Thumbnail is a validated JPEG preview.
type Thumbnail struct {
	MimeType string `json:"mimeType"`
	Base64   string `json:"base64"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

// Location is a pin or a live share. Missing coordinates are omitted, including when they are not 0.
// Ended marks the last position of a live share.
type Location struct {
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
	Name      *string  `json:"name,omitempty"`
	Address   *string  `json:"address,omitempty"`
	URL       *string  `json:"url,omitempty"`
	Ended     bool     `json:"ended,omitempty"`
}

// ReactionContent points at the message that was reacted to.
type ReactionContent struct {
	MessageID *string `json:"messageId"`
	Emoji     string  `json:"emoji"`
}

// Reaction is one history reaction kept on the normalized message.
type Reaction struct {
	SenderJID string  `json:"senderJid"`
	FromMe    bool    `json:"fromMe"`
	Emoji     string  `json:"emoji"`
	Timestamp *string `json:"timestamp"`
}

// Receipt is one recipient's delivery state.
type Receipt struct {
	MessageReference
	RecipientID *string `json:"recipientId"`
	DeliveredAt *string `json:"deliveredAt"`
	ReadAt      *string `json:"readAt"`
	PlayedAt    *string `json:"playedAt"`
}

// Interactive is a buttons, list or native-flow message.
type Interactive struct {
	Title   *string             `json:"title"`
	Footer  *string             `json:"footer"`
	Payment *Payment            `json:"payment,omitempty"`
	Buttons []InteractiveButton `json:"buttons"`
	List    *InteractiveList    `json:"list,omitempty"`
}

// InteractiveButton is one action. Text is null when WhatsApp sent no label.
// URL is null unless the kind is url.
type InteractiveButton struct {
	Kind string  `json:"kind"`
	Text *string `json:"text"`
	ID   *string `json:"id"`
	URL  *string `json:"url"`
}

// Payment is a validated review-and-pay PIX payload.
type Payment struct {
	ReferenceID string        `json:"referenceId"`
	Currency    string        `json:"currency"`
	TotalAmount PaymentAmount `json:"totalAmount"`
	Items       []PaymentItem `json:"items"`
	PixCode     string        `json:"pixCode"`
}

// PaymentAmount is the integer amount and its decimal offset.
type PaymentAmount struct {
	Value  int64 `json:"value"`
	Offset int64 `json:"offset"`
}

// PaymentItem is one line of a review-and-pay order.
type PaymentItem struct {
	Name     string `json:"name"`
	Quantity int64  `json:"quantity"`
}

// InteractiveList is a list message body. ButtonText is null when WhatsApp sent none.
type InteractiveList struct {
	ButtonText *string              `json:"buttonText"`
	Sections   []InteractiveSection `json:"sections"`
}

// InteractiveSection is one group of list rows.
type InteractiveSection struct {
	Title *string          `json:"title"`
	Rows  []InteractiveRow `json:"rows"`
}

// InteractiveRow is one selectable list row.
type InteractiveRow struct {
	ID          *string `json:"id"`
	Title       string  `json:"title"`
	Description *string `json:"description"`
}
