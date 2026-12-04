package webhooks

import "encoding/json"

// LogDTO is the realtime logs.entry payload. The dispatcher fills it when webhook delivery exists.
type LogDTO struct {
	ID                 string          `json:"id"`
	URL                *string         `json:"url"`
	WebhookID          string          `json:"webhookId"`
	CreatedAt          string          `json:"createdAt"`
	Response           json.RawMessage `json:"response"`
	Event              *string         `json:"event"`
	SessionID          *string         `json:"sessionId"`
	WebhookDisplayName *string         `json:"webhookDisplayName"`
	WaSessionEventID   *string         `json:"waSessionEventId"`
	Payload            json.RawMessage `json:"payload"`
	MessageID          *string         `json:"messageId"`
	ParentLogID        *string         `json:"parentLogId,omitempty"`
}
