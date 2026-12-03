package sessions

import (
	"time"

	"github.com/benalexb/zappaz-go/internal/db/dbq"
)

type sessionDTO struct {
	ID                string     `json:"id"`
	Status            *string    `json:"status"`
	DisconnectedAt    *string    `json:"disconnectedAt"`
	ConnectedAt       *string    `json:"connectedAt"`
	JID               *string    `json:"jid"`
	Enabled           bool       `json:"enabled"`
	UserID            *string    `json:"userId"`
	ProfilePictureURL *string    `json:"profilePictureUrl"`
	DisplayName       *string    `json:"displayName"`
	Archived          bool       `json:"archived"`
	Config            *configDTO `json:"config"`
}

type configDTO struct {
	SyncFullHistory      bool    `json:"syncFullHistory"`
	MarkOnlineOnConnect  bool    `json:"markOnlineOnConnect"`
	IgnoreGroups         bool    `json:"ignoreGroups"`
	ClientConnectionName *string `json:"clientConnectionName"`
	RejectCalls          bool    `json:"rejectCalls"`
	MessageOnCall        *string `json:"messageOnCall"`
	SignatureEnabled     bool    `json:"signatureEnabled"`
	SignatureName        string  `json:"signatureName"`
}

type detailDTO struct {
	sessionDTO
	QR *string `json:"qrCodeBase64"`
}

func dtoFromPublic(row dbq.GetPublicSessionRow) sessionDTO {
	out := sessionDTO{
		ID: row.ID, Status: row.Status, DisconnectedAt: isoPtr(row.DisconnectedAt),
		ConnectedAt: isoPtr(row.ConnectedAt), JID: row.Jid, Enabled: row.Enabled,
		UserID: row.UserID, ProfilePictureURL: row.ProfilePictureUrl, DisplayName: row.DisplayName,
		Archived: row.Archived,
	}
	if row.HasConfig {
		out.Config = &configDTO{
			SyncFullHistory: row.SyncFullHistory, MarkOnlineOnConnect: row.MarkOnlineOnConnect,
			IgnoreGroups: row.IgnoreGroups, ClientConnectionName: row.ClientConnectionName,
			RejectCalls: row.RejectCalls, MessageOnCall: row.MessageOnCall,
			SignatureEnabled: row.SignatureEnabled, SignatureName: row.SignatureName,
		}
	}
	return out
}

func dtoFromList(row dbq.ListFilteredSessionsRow) sessionDTO {
	return dtoFromPublic(dbq.GetPublicSessionRow(row))
}

func isoPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format("2006-01-02T15:04:05.000Z")
	return &s
}
