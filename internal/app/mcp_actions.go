package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/mcpserver"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/waapi"
)

// The MCP tool surface is split across files. Session methods live with the type.
var _ mcpserver.Backend = (*mcpBackend)(nil)

func (b *mcpBackend) SendMessage(ctx context.Context, sessionID, kind string, data map[string]any) (any, error) {
	if !mcpSendKind(kind) {
		return nil, apperr.BadRequest("Invalid request data")
	}
	sign, err := b.mcpSignature(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	result, err := b.mcpSend(ctx, sessionID, kind, data, sign)
	if err != nil {
		return nil, err
	}
	// A nil send is the same internal failure the HTTP writer reports.
	if result == nil {
		return nil, mcpInternal(errors.New("send result is missing"))
	}
	body, err := wa.SendResponseJSON(result.Env)
	if err != nil {
		return nil, mcpInternal(err)
	}
	return body, nil
}

func (b *mcpBackend) DeleteMessage(ctx context.Context, sessionID, messageID string) (any, error) {
	result, err := waapi.DeleteMessage(ctx, sessionID, messageID, b.messages.Sender, b.messages.Store)
	if err != nil {
		return nil, err
	}
	if result.Err != nil {
		return nil, result.Err
	}
	// The MCP wrapper would report a nil result as {"status":"success"}.
	if result.Deleted == nil {
		return nil, mcpInternal(errors.New("delete result is missing"))
	}
	return mcpDeletedJSON(result.Deleted)
}

func (b *mcpBackend) EditMessage(ctx context.Context, sessionID, messageID string, data map[string]any) (any, error) {
	dto, err := waapi.EditMessage(ctx, sessionID, messageID, data, b.messages.Sender, b.messages.Store)
	if err != nil {
		return nil, err
	}
	return dto, nil
}

func (b *mcpBackend) ListGroups(ctx context.Context, sessionID string) (any, error) {
	groups, err := b.actions.ListGroups(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	// Raw JSON keeps participants for the MCP handler to strip. Nil would become a success object.
	if groups == nil {
		groups = []httpapi.GroupDTO{}
	}
	raw, err := encodeJSON(groups)
	if err != nil {
		return nil, mcpInternal(err)
	}
	return raw, nil
}

func (b *mcpBackend) GroupParticipants(ctx context.Context, sessionID, groupID string) (any, error) {
	groups, err := b.actions.ListGroups(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		if group.ID != groupID {
			continue
		}
		return mcpSlice(group.Participants), nil
	}
	return nil, apperr.NotFound("Group not found")
}

func (b *mcpBackend) ListGroupMessages(ctx context.Context, sessionID, groupID string, limit int, before, after string) (any, error) {
	list, err := b.groups.ListGroupMessages(ctx, sessionID, groupID, b.secret, chat.MessageQuery{Limit: limit, Before: before, After: after})
	if err != nil {
		return nil, err
	}
	return list.Envelope(), nil
}

func (b *mcpBackend) CreateGroup(ctx context.Context, sessionID string, data map[string]any) (any, error) {
	subject, err := mcpString(data, "subject")
	if err != nil {
		return nil, err
	}
	description, err := mcpOptionalString(data, "description")
	if err != nil {
		return nil, err
	}
	participants := []string{}
	if _, ok := data["participants"]; ok {
		participants, err = mcpStrings(data["participants"])
		if err != nil {
			return nil, err
		}
	}
	group, err := b.actions.CreateGroup(ctx, sessionID, httpapi.CreateGroupInput{
		Subject: subject, Description: description, Participants: participants,
	})
	if err != nil {
		return nil, err
	}
	return group, nil
}

func (b *mcpBackend) UpdateGroup(ctx context.Context, sessionID, groupID string, data map[string]any) (any, error) {
	in, err := mcpUpdateGroup(data)
	if err != nil {
		return nil, err
	}
	if err := b.actions.UpdateGroup(ctx, sessionID, groupID, in); err != nil {
		return nil, err
	}
	return nil, nil
}

func (b *mcpBackend) ChangeParticipants(ctx context.Context, sessionID, groupID, action string, participants []string) (any, error) {
	rows, err := b.actions.UpdateGroupParticipants(ctx, sessionID, groupID, action, participants)
	if err != nil {
		return nil, err
	}
	return mcpSlice(rows), nil
}

func (b *mcpBackend) SendGroupInvite(ctx context.Context, sessionID, groupID string, data map[string]any) (any, error) {
	number, err := mcpString(data, "number")
	if err != nil {
		return nil, err
	}
	message, err := mcpOptionalString(data, "message")
	if err != nil {
		return nil, err
	}
	raw, err := b.actions.SendGroupInvite(ctx, sessionID, groupID, httpapi.GroupInviteInput{
		Number: number, Message: message,
	})
	if err != nil {
		return nil, err
	}
	return mcpObject(raw), nil
}

// UpdateGroupPicture does not check the source like UpdateDisplayPicture. zappaz-lite only refuses an empty one here.
func (b *mcpBackend) UpdateGroupPicture(ctx context.Context, sessionID string, data map[string]any) (any, error) {
	identifier, err := mcpString(data, "identifier")
	if err != nil {
		return nil, err
	}
	source, err := mcpString(data, "source")
	if err != nil {
		return nil, err
	}
	if err := b.actions.UpdateDisplayPicture(ctx, sessionID, identifier, source); err != nil {
		return nil, err
	}
	return nil, nil
}

func (b *mcpBackend) GetDisplayPicture(ctx context.Context, sessionID, identifier string) (any, error) {
	picture, err := b.actions.GetDisplayPicture(ctx, sessionID, identifier)
	if err != nil {
		return nil, err
	}
	return picture, nil
}

func (b *mcpBackend) UpdateDisplayPicture(ctx context.Context, sessionID string, data map[string]any) (any, error) {
	identifier, source, err := httpapi.ParseDisplayPicture(data, b.messages.Limits.MaxBase64Chars, b.messages.Limits.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	if err := b.actions.UpdateDisplayPicture(ctx, sessionID, identifier, source); err != nil {
		return nil, err
	}
	return nil, nil
}

func (b *mcpBackend) UpdateProfileStatus(ctx context.Context, sessionID, status string) (any, error) {
	if err := b.actions.UpdateProfileStatus(ctx, sessionID, status); err != nil {
		return nil, err
	}
	return nil, nil
}

func (b *mcpBackend) UpdateProfileName(ctx context.Context, sessionID, name string) (any, error) {
	if err := b.actions.UpdateProfileName(ctx, sessionID, name); err != nil {
		return nil, err
	}
	return nil, nil
}

func (b *mcpBackend) IsOnWhatsApp(ctx context.Context, sessionID, jid string) (any, error) {
	on, err := b.actions.IsOnWhatsApp(ctx, sessionID, jid)
	if err != nil {
		return nil, err
	}
	return map[string]bool{"isOnWhatsApp": on}, nil
}

func (b *mcpBackend) GetAbout(ctx context.Context, sessionID, jid string) (any, error) {
	rows, err := b.actions.GetAbout(ctx, sessionID, jid)
	if err != nil {
		return nil, err
	}
	return mcpSlice(rows), nil
}

func (b *mcpBackend) BlockContact(ctx context.Context, sessionID, jid string) (any, error) {
	if err := b.actions.BlockContact(ctx, sessionID, jid); err != nil {
		return nil, err
	}
	return nil, nil
}

func (b *mcpBackend) UnblockContact(ctx context.Context, sessionID, jid string) (any, error) {
	if err := b.actions.UnblockContact(ctx, sessionID, jid); err != nil {
		return nil, err
	}
	return nil, nil
}

func (b *mcpBackend) mcpSend(ctx context.Context, sessionID, kind string, data map[string]any, sign chat.SignatureConfig) (*wa.SendResult, error) {
	sender := b.messages.Sender
	limits := b.messages.Limits
	switch kind {
	case "text":
		return waapi.SendText(ctx, sessionID, data, sender, sign, limits)
	case "image":
		return waapi.SendImage(ctx, sessionID, data, sender, sign, limits, outbound.DecodeMediaSource, b.mcpUploader(sessionID))
	case "video":
		return waapi.SendVideo(ctx, sessionID, data, sender, sign, limits, outbound.DecodeMediaSource, b.mcpUploader(sessionID))
	case "audio":
		return waapi.SendAudio(ctx, sessionID, data, sender, sign, limits, outbound.DecodeMediaSource, b.mcpUploader(sessionID))
	case "document":
		return waapi.SendDocument(ctx, sessionID, data, sender, sign, limits, outbound.DecodeMediaSource, b.mcpUploader(sessionID))
	case "contact":
		return waapi.SendContact(ctx, sessionID, data, sender, sign, limits)
	case "location":
		return waapi.SendLocation(ctx, sessionID, data, sender, sign, limits, outbound.Geocode)
	default:
		return nil, apperr.BadRequest("Invalid request data")
	}
}

func (b *mcpBackend) mcpUploader(sessionID string) wa.MediaUploader {
	if b.messages.PrepareUpload == nil {
		return nil
	}
	return b.messages.PrepareUpload(sessionID)
}

func (b *mcpBackend) mcpSignature(ctx context.Context, sessionID string) (chat.SignatureConfig, error) {
	if b.messages.Signatures == nil {
		return chat.SignatureConfig{}, mcpInternal(errors.New("signature lookup is not configured"))
	}
	cfg, err := b.messages.Signatures(ctx, sessionID)
	if err == nil {
		return cfg, nil
	}
	var app *apperr.Error
	if errors.As(err, &app) {
		return chat.SignatureConfig{}, err
	}
	return chat.SignatureConfig{}, mcpInternal(err)
}

func mcpSendKind(kind string) bool {
	switch kind {
	case "text", "image", "video", "audio", "document", "contact", "location":
		return true
	default:
		return false
	}
}

func mcpUpdateGroup(data map[string]any) (httpapi.UpdateGroupInput, error) {
	subject, err := mcpOptionalString(data, "subject")
	if err != nil {
		return httpapi.UpdateGroupInput{}, err
	}
	description, err := mcpOptionalString(data, "description")
	if err != nil {
		return httpapi.UpdateGroupInput{}, err
	}
	post, err := mcpOptionalBool(data, "onlyAdminsCanPost")
	if err != nil {
		return httpapi.UpdateGroupInput{}, err
	}
	edit, err := mcpOptionalBool(data, "onlyAdminsCanEditInfo")
	if err != nil {
		return httpapi.UpdateGroupInput{}, err
	}
	return httpapi.UpdateGroupInput{
		Subject: subject, Description: description, OnlyAdminsCanPost: post, OnlyAdminsCanEditInfo: edit,
	}, nil
}

// mcpDeletedJSON is the value HTTP puts in "deleted". waapi.deletedJSON is unexported.
func mcpDeletedJSON(msg *chat.APIDeletedMessage) (any, error) {
	if msg.Envelope != nil {
		return wa.SendResponseJSON(msg.Envelope)
	}
	return map[string]any{"messageId": msg.MessageID}, nil
}

// mcpObject is the invite JSON object. A non-object stays raw.
func mcpObject(raw json.RawMessage) any {
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return raw
	}
	if _, ok := decoded.(map[string]any); !ok {
		return raw
	}
	return decoded
}

// mcpSlice keeps an empty list as []. A nil result becomes {"status":"success"} in the MCP wrapper.
func mcpSlice[T any](items []T) any {
	if items == nil {
		return []T{}
	}
	return items
}

func mcpString(data map[string]any, key string) (string, error) {
	value, ok := data[key].(string)
	if !ok {
		return "", apperr.BadRequest("Invalid request data")
	}
	return value, nil
}

func mcpOptionalString(data map[string]any, key string) (*string, error) {
	raw, ok := data[key]
	if !ok {
		return nil, nil
	}
	value, ok := raw.(string)
	if !ok {
		return nil, apperr.BadRequest("Invalid request data")
	}
	return &value, nil
}

func mcpOptionalBool(data map[string]any, key string) (*bool, error) {
	raw, ok := data[key]
	if !ok {
		return nil, nil
	}
	value, ok := raw.(bool)
	if !ok {
		return nil, apperr.BadRequest("Invalid request data")
	}
	return &value, nil
}

func mcpStrings(raw any) ([]string, error) {
	switch items := raw.(type) {
	case []string:
		if items == nil {
			return []string{}, nil
		}
		return items, nil
	case []any:
		out := make([]string, len(items))
		for i, item := range items {
			value, ok := item.(string)
			if !ok {
				return nil, apperr.BadRequest("Invalid request data")
			}
			out[i] = value
		}
		return out, nil
	default:
		return nil, apperr.BadRequest("Invalid request data")
	}
}

func mcpInternal(err error) error {
	out := apperr.New(http.StatusInternalServerError, apperr.CodeInternalServerError, "Internal server error")
	out.Cause = err
	return out
}
