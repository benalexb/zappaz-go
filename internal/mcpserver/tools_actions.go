package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func init() {
	registerSend("send_text_message", "text")
	registerSend("send_image_message", "image")
	registerSend("send_video_message", "video")
	registerSend("send_audio_message", "audio")
	registerSend("send_document_message", "document")
	registerSend("send_contact_message", "contact")
	registerSend("send_location_message", "location")

	actionTools["create_media_upload"] = createMediaUpload
	actionTools["delete_message"] = deleteMessage
	actionTools["edit_message"] = editMessage
	actionTools["list_conversations"] = listConversations
	actionTools["list_messages"] = listMessages
	actionTools["search_messages"] = searchMessages
	actionTools["get_message_media"] = getMessageMedia
	actionTools["create_media_download"] = createMediaDownload
	actionTools["transcribe_voice_message"] = transcribeVoiceMessage
	actionTools["send_reaction"] = sendReaction
	actionTools["fetch_older_messages"] = fetchOlderMessages
	actionTools["mark_conversation"] = markConversation
	actionTools["list_labels"] = listLabels
	actionTools["set_conversation_labels"] = setConversationLabels
	actionTools["list_contacts"] = listContacts
	actionTools["save_contact"] = saveContact
	actionTools["list_groups"] = listGroups
	actionTools["get_group_participants"] = getGroupParticipants
	actionTools["list_group_messages"] = listGroupMessages
	actionTools["create_group"] = createGroup
	actionTools["update_group"] = updateGroup

	registerParticipants("add_participants", "add")
	registerParticipants("remove_participants", "remove")
	registerParticipants("promote_participants", "promote")
	registerParticipants("demote_participants", "demote")

	actionTools["send_group_invite_link"] = sendGroupInvite
	actionTools["update_group_picture"] = updateGroupPicture
	actionTools["get_display_picture"] = getDisplayPicture
	actionTools["update_display_picture"] = updateDisplayPicture
	actionTools["update_profile_status"] = updateProfileStatus
	actionTools["update_profile_name"] = updateProfileName
	actionTools["is_on_whatsapp"] = isOnWhatsApp
	actionTools["get_about"] = getAbout
	actionTools["block_contact"] = blockContact
	actionTools["unblock_contact"] = unblockContact
}

func registerSend(name, kind string) {
	actionTools[name] = func(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
		data, err := objectArg(args, "data")
		if err != nil {
			return nil, err
		}
		return b.SendMessage(ctx, sessionID, kind, data)
	}
}

func registerParticipants(name, action string) {
	actionTools[name] = func(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
		groupID, err := stringArg(args, "groupId")
		if err != nil {
			return nil, err
		}
		// The MCP schema names this array "data"; there is no participants property.
		participants, err := stringSliceArg(args, "data")
		if err != nil {
			return nil, err
		}
		return b.ChangeParticipants(ctx, sessionID, groupID, action, participants)
	}
}

func createMediaUpload(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	kind, err := stringArg(args, "kind")
	if err != nil {
		return nil, err
	}
	size, err := intArg(args, "size")
	if err != nil {
		return nil, err
	}
	return b.CreateMediaUpload(ctx, sessionID, kind, int64(size))
}

func deleteMessage(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	messageID, err := stringArg(args, "messageId")
	if err != nil {
		return nil, err
	}
	return b.DeleteMessage(ctx, sessionID, messageID)
}

func editMessage(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	messageID, err := stringArg(args, "messageId")
	if err != nil {
		return nil, err
	}
	data, err := objectArg(args, "data")
	if err != nil {
		return nil, err
	}
	return b.EditMessage(ctx, sessionID, messageID, data)
}

// listGroups drops participants from each group. get_group_participants returns that list.
func listGroups(ctx context.Context, b Backend, sessionID string, _ map[string]any) (any, error) {
	groups, err := b.ListGroups(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return stripGroupParticipants(groups)
}

func getGroupParticipants(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	groupID, err := stringArg(args, "groupId")
	if err != nil {
		return nil, err
	}
	return b.GroupParticipants(ctx, sessionID, groupID)
}

// listGroupMessages reads the database, so classify does not ask for a connected session.
func listGroupMessages(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	groupID, err := stringArg(args, "groupId")
	if err != nil {
		return nil, err
	}
	limit, before, after, err := historyArgs(args)
	if err != nil {
		return nil, err
	}
	return b.ListGroupMessages(ctx, sessionID, groupID, limit, before, after)
}

func searchMessages(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	return b.SearchMessages(ctx, sessionID, args)
}

func getMessageMedia(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	conversationID, messageID, err := messageArgs(args)
	if err != nil {
		return nil, err
	}
	return b.GetMessageMedia(ctx, sessionID, conversationID, messageID)
}

func createMediaDownload(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	conversationID, messageID, err := messageArgs(args)
	if err != nil {
		return nil, err
	}
	return b.CreateMediaDownload(ctx, sessionID, conversationID, messageID)
}

func transcribeVoiceMessage(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	userID, _, err := callerUser(ctx)
	if err != nil {
		return nil, err
	}
	conversationID, messageID, err := messageArgs(args)
	if err != nil {
		return nil, err
	}
	return b.TranscribeVoiceMessage(ctx, userID, sessionID, conversationID, messageID)
}

func sendReaction(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	conversationID, messageID, err := messageArgs(args)
	if err != nil {
		return nil, err
	}
	emoji, err := stringArg(args, "emoji")
	if err != nil {
		return nil, err
	}
	return b.SendReaction(ctx, sessionID, conversationID, messageID, emoji)
}

func messageArgs(args map[string]any) (conversationID, messageID string, err error) {
	if conversationID, err = stringArg(args, "conversationId"); err != nil {
		return "", "", err
	}
	messageID, err = stringArg(args, "messageId")
	return conversationID, messageID, err
}

func listConversations(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	query, limit, cursor, err := searchArgs(args)
	if err != nil {
		return nil, err
	}
	labelID, err := optionalStringArg(args, "labelId")
	if err != nil {
		return nil, err
	}
	return b.ListConversations(ctx, sessionID, query, labelID, limit, cursor)
}

func listContacts(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	query, limit, cursor, err := searchArgs(args)
	if err != nil {
		return nil, err
	}
	return b.ListContacts(ctx, sessionID, query, limit, cursor)
}

// searchArgs reads the arguments of the tools that list what a query finds.
func searchArgs(args map[string]any) (query string, limit int, cursor string, err error) {
	if query, err = optionalStringArg(args, "query"); err != nil {
		return "", 0, "", err
	}
	if limit, err = intArg(args, "limit"); err != nil {
		return "", 0, "", err
	}
	if cursor, err = optionalStringArg(args, "cursor"); err != nil {
		return "", 0, "", err
	}
	return query, limit, cursor, nil
}

func fetchOlderMessages(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	conversationID, err := stringArg(args, "conversationId")
	if err != nil {
		return nil, err
	}
	return b.FetchOlderMessages(ctx, sessionID, conversationID)
}

func markConversation(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	conversationID, err := stringArg(args, "conversationId")
	if err != nil {
		return nil, err
	}
	read, ok := args["read"].(bool)
	if !ok {
		return nil, invalidRequest()
	}
	return b.MarkConversation(ctx, sessionID, conversationID, read)
}

func listLabels(ctx context.Context, b Backend, sessionID string, _ map[string]any) (any, error) {
	return b.ListLabels(ctx, sessionID)
}

func setConversationLabels(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	conversationID, err := stringArg(args, "conversationId")
	if err != nil {
		return nil, err
	}
	labelIDs, err := stringSliceArg(args, "labelIds")
	if err != nil {
		return nil, err
	}
	return b.SetConversationLabels(ctx, sessionID, conversationID, labelIDs)
}

func saveContact(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	return b.SaveContact(ctx, sessionID, args)
}

func listMessages(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	conversationID, err := stringArg(args, "conversationId")
	if err != nil {
		return nil, err
	}
	limit, before, after, err := historyArgs(args)
	if err != nil {
		return nil, err
	}
	return b.ListMessages(ctx, sessionID, conversationID, limit, before, after)
}

// historyArgs reads the paging arguments of the tools that list messages.
func historyArgs(args map[string]any) (limit int, before, after string, err error) {
	if limit, err = intArg(args, "limit"); err != nil {
		return 0, "", "", err
	}
	if before, err = optionalStringArg(args, "before"); err != nil {
		return 0, "", "", err
	}
	if after, err = optionalStringArg(args, "after"); err != nil {
		return 0, "", "", err
	}
	if before != "" && after != "" {
		return 0, "", "", apperr.BadRequest("before and after are mutually exclusive")
	}
	return limit, before, after, nil
}

func createGroup(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	data, err := objectArg(args, "data")
	if err != nil {
		return nil, err
	}
	return b.CreateGroup(ctx, sessionID, data)
}

func updateGroup(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	groupID, err := stringArg(args, "groupId")
	if err != nil {
		return nil, err
	}
	data, err := objectArg(args, "data")
	if err != nil {
		return nil, err
	}
	return b.UpdateGroup(ctx, sessionID, groupID, data)
}

func sendGroupInvite(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	groupID, err := stringArg(args, "groupId")
	if err != nil {
		return nil, err
	}
	data, err := objectArg(args, "data")
	if err != nil {
		return nil, err
	}
	return b.SendGroupInvite(ctx, sessionID, groupID, data)
}

func updateGroupPicture(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	data, err := objectArg(args, "data")
	if err != nil {
		return nil, err
	}
	return b.UpdateGroupPicture(ctx, sessionID, data)
}

func getDisplayPicture(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	identifier, err := stringArg(args, "identifier")
	if err != nil {
		return nil, err
	}
	return b.GetDisplayPicture(ctx, sessionID, identifier)
}

func updateDisplayPicture(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	data, err := objectArg(args, "data")
	if err != nil {
		return nil, err
	}
	return b.UpdateDisplayPicture(ctx, sessionID, data)
}

func updateProfileStatus(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	status, err := objectString(args, "data", "status")
	if err != nil {
		return nil, err
	}
	return b.UpdateProfileStatus(ctx, sessionID, status)
}

func updateProfileName(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	name, err := objectString(args, "data", "name")
	if err != nil {
		return nil, err
	}
	return b.UpdateProfileName(ctx, sessionID, name)
}

func isOnWhatsApp(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	jid, err := stringArg(args, "jid")
	if err != nil {
		return nil, err
	}
	return b.IsOnWhatsApp(ctx, sessionID, jid)
}

func getAbout(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	jid, err := stringArg(args, "jid")
	if err != nil {
		return nil, err
	}
	return b.GetAbout(ctx, sessionID, jid)
}

func blockContact(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	jid, err := stringArg(args, "jid")
	if err != nil {
		return nil, err
	}
	return b.BlockContact(ctx, sessionID, jid)
}

func unblockContact(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	jid, err := stringArg(args, "jid")
	if err != nil {
		return nil, err
	}
	return b.UnblockContact(ctx, sessionID, jid)
}

func invalidRequest() error {
	return apperr.BadRequest("Invalid request data")
}

func objectArg(args map[string]any, key string) (map[string]any, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, invalidRequest()
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return nil, invalidRequest()
	}
	return data, nil
}

func objectString(args map[string]any, objectKey, field string) (string, error) {
	data, err := objectArg(args, objectKey)
	if err != nil {
		return "", err
	}
	return stringArg(data, field)
}

func stringArg(args map[string]any, key string) (string, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return "", invalidRequest()
	}
	value, ok := raw.(string)
	if !ok {
		return "", invalidRequest()
	}
	return value, nil
}

// optionalStringArg is "" for a missing key.
func optionalStringArg(args map[string]any, key string) (string, error) {
	if _, ok := args[key]; !ok {
		return "", nil
	}
	return stringArg(args, key)
}

// intArg reads a number the tool schema has already defaulted and bounded.
func intArg(args map[string]any, key string) (int, error) {
	raw, ok := args[key].(json.Number)
	if !ok {
		return 0, invalidRequest()
	}
	value, err := strconv.Atoi(raw.String())
	if err != nil {
		return 0, invalidRequest()
	}
	return value, nil
}

func stringSliceArg(args map[string]any, key string) ([]string, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, invalidRequest()
	}
	switch ids := raw.(type) {
	case []string:
		return ids, nil
	case []any:
		return stringsFromAny(ids)
	default:
		return nil, invalidRequest()
	}
}

func stringsFromAny(items []any) ([]string, error) {
	ids := make([]string, len(items))
	for i, item := range items {
		id, ok := item.(string)
		if !ok {
			return nil, invalidRequest()
		}
		ids[i] = id
	}
	return ids, nil
}

func stripGroupParticipants(value any) (any, error) {
	switch groups := value.(type) {
	case []map[string]any:
		return copyMapGroups(groups), nil
	case []any:
		return copyAnyGroups(groups), nil
	case json.RawMessage:
		return stripRawGroups(groups)
	default:
		return value, nil
	}
}

func stripRawGroups(raw json.RawMessage) (any, error) {
	var groups []any
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, fmt.Errorf("list groups: %w", err)
	}
	return copyAnyGroups(groups), nil
}

func copyMapGroups(groups []map[string]any) []map[string]any {
	if groups == nil {
		return nil
	}
	out := make([]map[string]any, len(groups))
	for i, group := range groups {
		out[i] = copyGroupWithoutParticipants(group)
	}
	return out
}

func copyAnyGroups(groups []any) []any {
	if groups == nil {
		return nil
	}
	out := make([]any, len(groups))
	for i, group := range groups {
		mapped, ok := group.(map[string]any)
		if !ok {
			out[i] = group
			continue
		}
		out[i] = copyGroupWithoutParticipants(mapped)
	}
	return out
}

// Clone so stripping does not mutate a cached group list.
func copyGroupWithoutParticipants(group map[string]any) map[string]any {
	out := maps.Clone(group)
	delete(out, "participants")
	return out
}
