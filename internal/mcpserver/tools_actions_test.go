package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/google/go-cmp/cmp"
)

const actionSessionID = "s1"

type actionCall struct {
	method       string
	sessionID    string
	kind         string
	messageID    string
	groupID      string
	identifier   string
	action       string
	jid          string
	status       string
	name         string
	data         map[string]any
	participants []string
}

// actionBackend records the action call. Unused Backend methods stay inert.
type actionBackend struct {
	call   actionCall
	result any
	err    error
	groups any
}

func (b *actionBackend) Allow(context.Context, string, string, string) error { return nil }
func (b *actionBackend) Gate(context.Context, string) (bool, bool, error) {
	return false, false, nil
}
func (b *actionBackend) ListSessions(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (b *actionBackend) CreateSession(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (b *actionBackend) GetSession(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (b *actionBackend) UpdateSession(context.Context, string, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (b *actionBackend) DeleteSession(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (b *actionBackend) ConnectSession(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (b *actionBackend) LogoutSession(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (b *actionBackend) ListWebhooks(context.Context, string, map[string]any) (any, error) {
	return nil, nil
}
func (b *actionBackend) CreateWebhook(context.Context, string, map[string]any) (any, error) {
	return nil, nil
}
func (b *actionBackend) ListWebhookLogs(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (b *actionBackend) GetWebhookLog(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (b *actionBackend) RetryWebhookLog(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (b *actionBackend) UpdateWebhook(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (b *actionBackend) DeleteWebhook(context.Context, string, string) (any, error) {
	return nil, nil
}

func (b *actionBackend) SendMessage(_ context.Context, sessionID, kind string, data map[string]any) (any, error) {
	b.call = actionCall{method: "SendMessage", sessionID: sessionID, kind: kind, data: data}
	return b.result, b.err
}

func (b *actionBackend) CreateMediaUpload(_ context.Context, sessionID, kind string, size int64) (any, error) {
	b.call = actionCall{method: "CreateMediaUpload", sessionID: sessionID, kind: kind, data: map[string]any{"size": size}}
	return b.result, b.err
}

func (b *actionBackend) DeleteMessage(_ context.Context, sessionID, messageID string) (any, error) {
	b.call = actionCall{method: "DeleteMessage", sessionID: sessionID, messageID: messageID}
	return b.result, b.err
}

func (b *actionBackend) EditMessage(_ context.Context, sessionID, messageID string, data map[string]any) (any, error) {
	b.call = actionCall{method: "EditMessage", sessionID: sessionID, messageID: messageID, data: data}
	return b.result, b.err
}

func (b *actionBackend) ListGroups(_ context.Context, sessionID string) (any, error) {
	b.call = actionCall{method: "ListGroups", sessionID: sessionID}
	if b.err != nil {
		return nil, b.err
	}
	return b.groups, nil
}

func (b *actionBackend) GroupParticipants(_ context.Context, sessionID, groupID string) (any, error) {
	b.call = actionCall{method: "GroupParticipants", sessionID: sessionID, groupID: groupID}
	return b.result, b.err
}

func (b *actionBackend) SearchMessages(_ context.Context, sessionID string, args map[string]any) (any, error) {
	b.call = actionCall{method: "SearchMessages", sessionID: sessionID, data: args}
	return b.result, b.err
}

func (b *actionBackend) GetMessageMedia(_ context.Context, sessionID, conversationID, messageID string) (any, error) {
	b.call = actionCall{method: "GetMessageMedia", sessionID: sessionID, identifier: conversationID, messageID: messageID}
	return b.result, b.err
}

func (b *actionBackend) CreateMediaDownload(_ context.Context, sessionID, conversationID, messageID string) (any, error) {
	b.call = actionCall{method: "CreateMediaDownload", sessionID: sessionID, identifier: conversationID, messageID: messageID}
	return b.result, b.err
}

func (b *actionBackend) TranscribeVoiceMessage(_ context.Context, userID, sessionID, conversationID, messageID string) (any, error) {
	b.call = actionCall{method: "TranscribeVoiceMessage", sessionID: sessionID, identifier: conversationID, messageID: messageID, data: map[string]any{"user": userID}}
	return b.result, b.err
}

func (b *actionBackend) SendReaction(_ context.Context, sessionID, conversationID, messageID, emoji string) (any, error) {
	b.call = actionCall{method: "SendReaction", sessionID: sessionID, identifier: conversationID, messageID: messageID, data: map[string]any{"emoji": emoji}}
	return b.result, b.err
}

func (b *actionBackend) FetchOlderMessages(_ context.Context, sessionID, conversationID string) (any, error) {
	b.call = actionCall{method: "FetchOlderMessages", sessionID: sessionID, identifier: conversationID}
	return b.result, b.err
}

func (b *actionBackend) MarkConversation(_ context.Context, sessionID, conversationID string, read bool) (any, error) {
	b.call = actionCall{method: "MarkConversation", sessionID: sessionID, identifier: conversationID, data: map[string]any{"read": read}}
	return b.result, b.err
}

func (b *actionBackend) ListLabels(_ context.Context, sessionID string) (any, error) {
	b.call = actionCall{method: "ListLabels", sessionID: sessionID}
	return b.result, b.err
}

func (b *actionBackend) SetConversationLabels(_ context.Context, sessionID, conversationID string, labelIDs []string) (any, error) {
	b.call = actionCall{method: "SetConversationLabels", sessionID: sessionID, identifier: conversationID, data: map[string]any{"labelIds": labelIDs}}
	return b.result, b.err
}

func (b *actionBackend) ListContacts(_ context.Context, sessionID, query string, limit int, cursor string) (any, error) {
	b.call = actionCall{method: "ListContacts", sessionID: sessionID, data: map[string]any{"query": query, "limit": limit, "cursor": cursor}}
	return b.result, b.err
}

func (b *actionBackend) SaveContact(_ context.Context, sessionID string, data map[string]any) (any, error) {
	b.call = actionCall{method: "SaveContact", sessionID: sessionID, data: data}
	return b.result, b.err
}

func (b *actionBackend) ListConversations(_ context.Context, sessionID, query, labelID string, limit int, cursor string) (any, error) {
	b.call = actionCall{method: "ListConversations", sessionID: sessionID, data: map[string]any{"query": query, "labelId": labelID, "limit": limit, "cursor": cursor}}
	return b.result, b.err
}

func (b *actionBackend) ListMessages(_ context.Context, sessionID, conversationID string, limit int, before, after string) (any, error) {
	b.call = actionCall{
		method: "ListMessages", sessionID: sessionID,
		data: map[string]any{"conversationId": conversationID, "limit": limit, "before": before, "after": after},
	}
	return b.result, b.err
}

func (b *actionBackend) ListGroupMessages(_ context.Context, sessionID, groupID string, limit int, before, after string) (any, error) {
	b.call = actionCall{
		method: "ListGroupMessages", sessionID: sessionID, groupID: groupID,
		data: map[string]any{"limit": limit, "before": before, "after": after},
	}
	return b.result, b.err
}

func (b *actionBackend) CreateGroup(_ context.Context, sessionID string, data map[string]any) (any, error) {
	b.call = actionCall{method: "CreateGroup", sessionID: sessionID, data: data}
	return b.result, b.err
}

func (b *actionBackend) UpdateGroup(_ context.Context, sessionID, groupID string, data map[string]any) (any, error) {
	b.call = actionCall{method: "UpdateGroup", sessionID: sessionID, groupID: groupID, data: data}
	return b.result, b.err
}

func (b *actionBackend) ChangeParticipants(_ context.Context, sessionID, groupID, action string, participants []string) (any, error) {
	b.call = actionCall{
		method: "ChangeParticipants", sessionID: sessionID, groupID: groupID,
		action: action, participants: participants,
	}
	return b.result, b.err
}

func (b *actionBackend) SendGroupInvite(_ context.Context, sessionID, groupID string, data map[string]any) (any, error) {
	b.call = actionCall{method: "SendGroupInvite", sessionID: sessionID, groupID: groupID, data: data}
	return b.result, b.err
}

func (b *actionBackend) UpdateGroupPicture(_ context.Context, sessionID string, data map[string]any) (any, error) {
	b.call = actionCall{method: "UpdateGroupPicture", sessionID: sessionID, data: data}
	return b.result, b.err
}

func (b *actionBackend) GetDisplayPicture(_ context.Context, sessionID, identifier string) (any, error) {
	b.call = actionCall{method: "GetDisplayPicture", sessionID: sessionID, identifier: identifier}
	return b.result, b.err
}

func (b *actionBackend) UpdateDisplayPicture(_ context.Context, sessionID string, data map[string]any) (any, error) {
	b.call = actionCall{method: "UpdateDisplayPicture", sessionID: sessionID, data: data}
	return b.result, b.err
}

func (b *actionBackend) UpdateProfileStatus(_ context.Context, sessionID, status string) (any, error) {
	b.call = actionCall{method: "UpdateProfileStatus", sessionID: sessionID, status: status}
	return b.result, b.err
}

func (b *actionBackend) UpdateProfileName(_ context.Context, sessionID, name string) (any, error) {
	b.call = actionCall{method: "UpdateProfileName", sessionID: sessionID, name: name}
	return b.result, b.err
}

func (b *actionBackend) IsOnWhatsApp(_ context.Context, sessionID, jid string) (any, error) {
	b.call = actionCall{method: "IsOnWhatsApp", sessionID: sessionID, jid: jid}
	return b.result, b.err
}

func (b *actionBackend) GetAbout(_ context.Context, sessionID, jid string) (any, error) {
	b.call = actionCall{method: "GetAbout", sessionID: sessionID, jid: jid}
	return b.result, b.err
}

func (b *actionBackend) BlockContact(_ context.Context, sessionID, jid string) (any, error) {
	b.call = actionCall{method: "BlockContact", sessionID: sessionID, jid: jid}
	return b.result, b.err
}

func (b *actionBackend) UnblockContact(_ context.Context, sessionID, jid string) (any, error) {
	b.call = actionCall{method: "UnblockContact", sessionID: sessionID, jid: jid}
	return b.result, b.err
}

func callAction(t *testing.T, b Backend, name string, args map[string]any) (any, error) {
	t.Helper()
	fn := actionTools[name]
	if fn == nil {
		t.Fatalf("%s not registered", name)
	}
	return fn(withAccess(t.Context(), &accessState{user: caller}), b, actionSessionID, args)
}

func assertCall(t *testing.T, b *actionBackend, want actionCall) {
	t.Helper()
	if diff := cmp.Diff(want, b.call, cmp.AllowUnexported(actionCall{})); diff != "" {
		t.Fatalf("call mismatch (-want +got):\n%s", diff)
	}
}

func TestActionToolSend(t *testing.T) {
	t.Parallel()
	kinds := []struct{ tool, kind string }{
		{"send_text_message", "text"},
		{"send_image_message", "image"},
		{"send_video_message", "video"},
		{"send_audio_message", "audio"},
		{"send_document_message", "document"},
		{"send_contact_message", "contact"},
		{"send_location_message", "location"},
	}
	for _, tc := range kinds {
		t.Run(tc.tool, func(t *testing.T) {
			t.Parallel()
			data := map[string]any{"number": "n1", "payload": tc.kind}
			args := map[string]any{"data": data}
			if tc.tool == "send_text_message" {
				args["sessionId"] = "drop-me"
			}
			b := &actionBackend{result: "bare"}
			got, err := callAction(t, b, tc.tool, args)
			if err != nil || got != "bare" {
				t.Fatalf("got %#v err %v", got, err)
			}
			assertCall(t, b, actionCall{
				method: "SendMessage", sessionID: actionSessionID, kind: tc.kind, data: data,
			})
		})
	}
}

func TestActionToolDeleteUnconfirmed(t *testing.T) {
	t.Parallel()
	b := &actionBackend{err: errors.New("unconfirmed")}
	got, err := callAction(t, b, "delete_message", map[string]any{"messageId": "msg-1"})
	if !errors.Is(err, b.err) || got != nil {
		t.Fatalf("got %#v err %v", got, err)
	}
	assertCall(t, b, actionCall{method: "DeleteMessage", sessionID: actionSessionID, messageID: "msg-1"})
}

func TestActionToolListGroups(t *testing.T) {
	t.Parallel()
	t.Run("map", func(t *testing.T) {
		t.Parallel()
		original := []map[string]any{
			{"id": "g1", "subject": "A", "participants": []any{"p1"}},
			{"id": "g2", "subject": "B"},
		}
		b := &actionBackend{groups: original}
		got, err := callAction(t, b, "list_groups", nil)
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{
			{"id": "g1", "subject": "A"},
			{"id": "g2", "subject": "B"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("groups mismatch (-want +got):\n%s", diff)
		}
		if _, ok := original[0]["participants"]; !ok {
			t.Fatal("stripped the backend group list")
		}
	})
	t.Run("any", func(t *testing.T) {
		t.Parallel()
		b := &actionBackend{groups: []any{
			map[string]any{"id": "g1", "subject": "A", "participants": []any{"p1"}},
			"keep",
			nil,
		}}
		got, err := callAction(t, b, "list_groups", map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		want := []any{
			map[string]any{"id": "g1", "subject": "A"},
			"keep",
			nil,
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("groups mismatch (-want +got):\n%s", diff)
		}
	})
	t.Run("raw", func(t *testing.T) {
		t.Parallel()
		raw := json.RawMessage(`[{"id":"g1","subject":"A","participants":[{"id":"p1"}],"owner":"o"}]`)
		b := &actionBackend{groups: raw}
		got, err := callAction(t, b, "list_groups", nil)
		if err != nil {
			t.Fatal(err)
		}
		want := []any{map[string]any{"id": "g1", "subject": "A", "owner": "o"}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("groups mismatch (-want +got):\n%s", diff)
		}
	})
	t.Run("raw null", func(t *testing.T) {
		t.Parallel()
		b := &actionBackend{groups: json.RawMessage(`null`)}
		got, err := callAction(t, b, "list_groups", nil)
		if err != nil {
			t.Fatal(err)
		}
		var want []any
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("groups mismatch (-want +got):\n%s", diff)
		}
	})
	t.Run("raw empty", func(t *testing.T) {
		t.Parallel()
		b := &actionBackend{groups: json.RawMessage(`[]`)}
		got, err := callAction(t, b, "list_groups", nil)
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff([]any{}, got); diff != "" {
			t.Fatalf("groups mismatch (-want +got):\n%s", diff)
		}
	})
	t.Run("nil", func(t *testing.T) {
		t.Parallel()
		b := &actionBackend{}
		got, err := callAction(t, b, "list_groups", nil)
		if err != nil || got != nil {
			t.Fatalf("got %#v err %v", got, err)
		}
	})
	t.Run("other", func(t *testing.T) {
		t.Parallel()
		group := map[string]any{"id": "g1", "participants": []any{"p1"}}
		b := &actionBackend{groups: group}
		got, err := callAction(t, b, "list_groups", nil)
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(group, got); diff != "" {
			t.Fatalf("groups mismatch (-want +got):\n%s", diff)
		}
	})
	t.Run("bad json", func(t *testing.T) {
		t.Parallel()
		b := &actionBackend{groups: json.RawMessage(`{`)}
		got, err := callAction(t, b, "list_groups", nil)
		var syntax *json.SyntaxError
		if got != nil || !errors.As(err, &syntax) {
			t.Fatalf("got %#v err %v", got, err)
		}
	})
}

func TestActionToolParticipants(t *testing.T) {
	t.Parallel()
	actions := []struct{ tool, action string }{
		{"add_participants", "add"},
		{"remove_participants", "remove"},
		{"promote_participants", "promote"},
		{"demote_participants", "demote"},
	}
	for _, tc := range actions {
		t.Run(tc.tool, func(t *testing.T) {
			t.Parallel()
			b := &actionBackend{result: "changed"}
			got, err := callAction(t, b, tc.tool, map[string]any{
				"groupId": "group-1",
				"data":    []any{"a", "b"},
			})
			if err != nil || got != "changed" {
				t.Fatalf("got %#v err %v", got, err)
			}
			assertCall(t, b, actionCall{
				method: "ChangeParticipants", sessionID: actionSessionID, groupID: "group-1",
				action: tc.action, participants: []string{"a", "b"},
			})
		})
	}
	t.Run("string slice", func(t *testing.T) {
		t.Parallel()
		b := &actionBackend{result: "changed"}
		got, err := callAction(t, b, "add_participants", map[string]any{
			"groupId": "group-1",
			"data":    []string{"a", "b"},
		})
		if err != nil || got != "changed" {
			t.Fatalf("got %#v err %v", got, err)
		}
		assertCall(t, b, actionCall{
			method: "ChangeParticipants", sessionID: actionSessionID, groupID: "group-1",
			action: "add", participants: []string{"a", "b"},
		})
	})
}

func TestActionToolBlock(t *testing.T) {
	t.Parallel()
	b := &actionBackend{result: "blocked"}
	got, err := callAction(t, b, "block_contact", map[string]any{"jid": "jid-1"})
	if err != nil || got != "blocked" {
		t.Fatalf("got %#v err %v", got, err)
	}
	assertCall(t, b, actionCall{method: "BlockContact", sessionID: actionSessionID, jid: "jid-1"})
}

func TestActionToolCalls(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		args map[string]any
		want actionCall
	}{
		{
			name: "edit_message",
			args: map[string]any{"messageId": "msg-1", "data": map[string]any{"text": "novo", "mentions": []any{"5511988887777"}}},
			want: actionCall{method: "EditMessage", messageID: "msg-1", data: map[string]any{"text": "novo", "mentions": []any{"5511988887777"}}},
		},
		{
			name: "get_group_participants",
			args: map[string]any{"groupId": "group-1"},
			want: actionCall{method: "GroupParticipants", groupID: "group-1"},
		},
		{
			name: "list_group_messages",
			args: map[string]any{"groupId": "group-1", "limit": json.Number("7"), "after": "cursor"},
			want: actionCall{
				method: "ListGroupMessages", groupID: "group-1",
				data: map[string]any{"limit": 7, "before": "", "after": "cursor"},
			},
		},
		{
			name: "list_conversations",
			args: map[string]any{"query": "Ana", "labelId": "label-1", "limit": json.Number("7"), "cursor": "cursor"},
			want: actionCall{method: "ListConversations", data: map[string]any{"query": "Ana", "labelId": "label-1", "limit": 7, "cursor": "cursor"}},
		},
		{
			name: "search_messages",
			args: map[string]any{"query": "Ana", "fromMe": true},
			want: actionCall{method: "SearchMessages", data: map[string]any{"query": "Ana", "fromMe": true}},
		},
		{
			name: "create_media_upload",
			args: map[string]any{"kind": "image", "size": json.Number("70000")},
			want: actionCall{method: "CreateMediaUpload", kind: "image", data: map[string]any{"size": int64(70000)}},
		},
		{
			name: "get_message_media",
			args: map[string]any{"conversationId": "chat-1", "messageId": "wa-1"},
			want: actionCall{method: "GetMessageMedia", identifier: "chat-1", messageID: "wa-1"},
		},
		{
			name: "create_media_download",
			args: map[string]any{"conversationId": "chat-1", "messageId": "wa-1"},
			want: actionCall{method: "CreateMediaDownload", identifier: "chat-1", messageID: "wa-1"},
		},
		{
			name: "transcribe_voice_message",
			args: map[string]any{"conversationId": "chat-1", "messageId": "wa-1"},
			want: actionCall{method: "TranscribeVoiceMessage", identifier: "chat-1", messageID: "wa-1", data: map[string]any{"user": "caller-1"}},
		},
		{
			name: "send_reaction",
			args: map[string]any{"conversationId": "chat-1", "messageId": "wa-1", "emoji": "👍"},
			want: actionCall{method: "SendReaction", identifier: "chat-1", messageID: "wa-1", data: map[string]any{"emoji": "👍"}},
		},
		{
			name: "fetch_older_messages",
			args: map[string]any{"conversationId": "chat-1"},
			want: actionCall{method: "FetchOlderMessages", identifier: "chat-1"},
		},
		{
			name: "mark_conversation",
			args: map[string]any{"conversationId": "chat-1", "read": true},
			want: actionCall{method: "MarkConversation", identifier: "chat-1", data: map[string]any{"read": true}},
		},
		{name: "list_labels", want: actionCall{method: "ListLabels"}},
		{
			name: "set_conversation_labels",
			args: map[string]any{"conversationId": "chat-1", "labelIds": []any{"a", "b"}},
			want: actionCall{method: "SetConversationLabels", identifier: "chat-1", data: map[string]any{"labelIds": []string{"a", "b"}}},
		},
		{
			name: "list_contacts",
			args: map[string]any{"query": "Ana", "limit": json.Number("7"), "cursor": "cursor"},
			want: actionCall{method: "ListContacts", data: map[string]any{"query": "Ana", "limit": 7, "cursor": "cursor"}},
		},
		{
			name: "save_contact",
			args: map[string]any{"phoneNumber": "5511", "name": "Ana"},
			want: actionCall{method: "SaveContact", data: map[string]any{"phoneNumber": "5511", "name": "Ana"}},
		},
		{
			name: "list_messages",
			args: map[string]any{"conversationId": "chat-1", "limit": json.Number("7"), "before": "cursor"},
			want: actionCall{
				method: "ListMessages",
				data:   map[string]any{"conversationId": "chat-1", "limit": 7, "before": "cursor", "after": ""},
			},
		},
		{
			name: "create_group",
			args: map[string]any{"data": map[string]any{
				"subject": "Grupo", "description": "desc", "participants": []any{"a"},
			}},
			want: actionCall{method: "CreateGroup", data: map[string]any{
				"subject": "Grupo", "description": "desc", "participants": []any{"a"},
			}},
		},
		{
			name: "update_group",
			args: map[string]any{"groupId": "group-1", "data": map[string]any{"subject": "Novo"}},
			want: actionCall{method: "UpdateGroup", groupID: "group-1", data: map[string]any{"subject": "Novo"}},
		},
		{
			name: "send_group_invite_link",
			args: map[string]any{"groupId": "group-1", "data": map[string]any{"number": "n1", "message": "entra"}},
			want: actionCall{
				method: "SendGroupInvite", groupID: "group-1",
				data: map[string]any{"number": "n1", "message": "entra"},
			},
		},
		{
			name: "update_group_picture",
			args: map[string]any{"data": map[string]any{"identifier": "group-1", "source": "source-1"}},
			want: actionCall{method: "UpdateGroupPicture", data: map[string]any{"identifier": "group-1", "source": "source-1"}},
		},
		{
			name: "get_display_picture",
			args: map[string]any{"identifier": "id-1"},
			want: actionCall{method: "GetDisplayPicture", identifier: "id-1"},
		},
		{
			name: "update_display_picture",
			args: map[string]any{"data": map[string]any{"identifier": "id-1", "source": "source-1"}},
			want: actionCall{method: "UpdateDisplayPicture", data: map[string]any{"identifier": "id-1", "source": "source-1"}},
		},
		{
			name: "update_profile_status",
			args: map[string]any{"data": map[string]any{"status": "recado"}},
			want: actionCall{method: "UpdateProfileStatus", status: "recado"},
		},
		{
			name: "update_profile_name",
			args: map[string]any{"data": map[string]any{"name": "Nome"}},
			want: actionCall{method: "UpdateProfileName", name: "Nome"},
		},
		{
			name: "is_on_whatsapp",
			args: map[string]any{"jid": "jid-1"},
			want: actionCall{method: "IsOnWhatsApp", jid: "jid-1"},
		},
		{
			name: "get_about",
			args: map[string]any{"jid": "jid-1"},
			want: actionCall{method: "GetAbout", jid: "jid-1"},
		},
		{
			name: "unblock_contact",
			args: map[string]any{"jid": "jid-1"},
			want: actionCall{method: "UnblockContact", jid: "jid-1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := &actionBackend{result: "ok"}
			got, err := callAction(t, b, tc.name, tc.args)
			if err != nil || got != "ok" {
				t.Fatalf("got %#v err %v", got, err)
			}
			want := tc.want
			want.sessionID = actionSessionID
			assertCall(t, b, want)
		})
	}
}

func TestActionToolMissingData(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"send without data", "send_text_message", map[string]any{}},
		{"send data not object", "send_image_message", map[string]any{"data": "x"}},
		{"edit without data", "edit_message", map[string]any{"messageId": "m1"}},
		{"create without data", "create_group", map[string]any{}},
		{"update without data", "update_group", map[string]any{"groupId": "g1"}},
		{"participants without data", "remove_participants", map[string]any{"groupId": "g1"}},
		{"participants not strings", "promote_participants", map[string]any{"groupId": "g1", "data": []any{"ok", 2}}},
		{"participants object", "demote_participants", map[string]any{"groupId": "g1", "data": map[string]any{"participants": []any{"a"}}}},
		{"invite without data", "send_group_invite_link", map[string]any{"groupId": "g1"}},
		{"group picture without data", "update_group_picture", nil},
		{"display picture update without data", "update_display_picture", map[string]any{}},
		{"status without data", "update_profile_status", map[string]any{}},
		{"status missing", "update_profile_status", map[string]any{"data": map[string]any{}}},
		{"status not string", "update_profile_status", map[string]any{"data": map[string]any{"status": 1}}},
		{"name missing", "update_profile_name", map[string]any{"data": map[string]any{}}},
		{"delete without id", "delete_message", map[string]any{}},
		{"picture without identifier", "get_display_picture", map[string]any{}},
		{"block without jid", "block_contact", map[string]any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := &actionBackend{result: "should-not-return"}
			got, err := callAction(t, b, tc.tool, tc.args)
			if got != nil {
				t.Fatalf("result %#v", got)
			}
			var app *apperr.Error
			if !errors.As(err, &app) {
				t.Fatalf("err %v", err)
			}
			if app.Status != http.StatusBadRequest || app.Code != apperr.CodeBadRequest || app.Message != "Invalid request data" {
				t.Fatalf("status %d code %s msg %q", app.Status, app.Code, app.Message)
			}
			if b.call.method != "" {
				t.Fatalf("backend called: %+v", b.call)
			}
		})
	}
}

func TestActionToolBackendError(t *testing.T) {
	t.Parallel()
	t.Run("send", func(t *testing.T) {
		t.Parallel()
		want := errors.New("send down")
		b := &actionBackend{err: want}
		got, err := callAction(t, b, "send_audio_message", map[string]any{"data": map[string]any{"source": "s"}})
		if got != nil || !errors.Is(err, want) || err.Error() != want.Error() {
			t.Fatalf("got %#v err %v", got, err)
		}
		if b.call.method != "SendMessage" || b.call.kind != "audio" {
			t.Fatalf("call %+v", b.call)
		}
	})
	t.Run("list groups", func(t *testing.T) {
		t.Parallel()
		want := errors.New("groups down")
		b := &actionBackend{
			err:    want,
			groups: []map[string]any{{"id": "g1", "participants": []any{"p"}}},
		}
		got, err := callAction(t, b, "list_groups", nil)
		if got != nil || !errors.Is(err, want) || err.Error() != want.Error() {
			t.Fatalf("got %#v err %v", got, err)
		}
	})
}
